package minecraft

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
)

const maxBackupEntries = 100000

type WorldBackup struct {
	Name      string
	Size      int64
	CreatedAt time.Time
}

var transferPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var backupPattern = regexp.MustCompile(`^[a-f0-9]{32}\.zip$`)

func backupName() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]) + ".zip", err
}

func (m *Manager) backupRoot(id uint) (*os.Root, error) {
	base, err := m.backupOptions.open(m.root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	p := strconv.FormatUint(uint64(id), 10)
	if err := base.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	i, err := base.Lstat(p)
	if err != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("unsafe backup directory")
	}
	return base.OpenRoot(p)
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (r cancelReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

type limitedWriter struct {
	w    io.Writer
	left int64
}

func (w *limitedWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > w.left {
		return 0, fmt.Errorf("%w: archive exceeds configured size or available disk space", ErrInvalid)
	}
	n, e := w.w.Write(b)
	w.left -= int64(n)
	return n, e
}

func (m *Manager) backup(ctx context.Context, id uint) error {
	root, close, err := m.openWorld(id)
	if err != nil {
		return err
	}
	defer close()
	dest, err := m.backupRoot(id)
	if err != nil {
		return err
	}
	defer dest.Close()
	// The world lease excludes another backup for this server. Remove only
	// our unpublished temporary artifacts from a previously interrupted process.
	if err := cleanBackupTemps(dest); err != nil {
		return err
	}
	name, err := backupName()
	if err != nil {
		return err
	}
	tmp := name + ".tmp"
	f, err := dest.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dest.Remove(tmp)
	defer f.Close()
	available, err := freeBackupBytes(dest)
	if err != nil {
		return err
	}
	cap := min(m.backupOptions.ArchiveLimit, available)
	if cap <= 0 {
		return fmt.Errorf("%w: insufficient backup disk space", ErrInvalid)
	}
	zw := zip.NewWriter(&limitedWriter{f, cap})
	m.installProgress(ctx, "Creating world archive")
	var total int64
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if managedPath(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if _, err := worldPath(p, false); err != nil {
			return err
		}
		info, err := checkedPath(root, p, false)
		if err != nil {
			return err
		}
		count++
		if count > maxBackupEntries {
			return fmt.Errorf("%w: too many entries", ErrInvalid)
		}
		if info.IsDir() {
			_, err = zw.Create(p + "/")
			return err
		}
		if !regularWorldFile(info) || info.Size() > m.backupOptions.ExpandedLimit-total {
			return fmt.Errorf("%w: unsupported file or backup exceeds configured expanded limit", ErrInvalid)
		}
		total += info.Size()
		if count%32 == 1 {
			m.installProgress(ctx, fmt.Sprintf("Archiving %d files, %d bytes", count, total))
		}
		src, err := root.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		actual, err := src.Stat()
		if err != nil || !regularWorldFile(actual) || actual.Size() != info.Size() {
			return ErrConflict
		}
		header := &zip.FileHeader{Name: p, Method: zip.Deflate}
		header.SetMode(0600)
		w, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		n, err := io.Copy(w, io.LimitReader(cancelReader{ctx, src}, info.Size()+1))
		if err != nil {
			return err
		}
		if n != info.Size() {
			return ErrConflict
		}
		return ctx.Err()
	})
	ce := zw.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	m.installProgress(ctx, "Verifying archive integrity")
	if err := verifyArchive(ctx, dest, tmp); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := m.server(id)
	if err != nil {
		return err
	}
	info, err := dest.Stat(tmp)
	if err != nil {
		return err
	}
	old, err := listBackups(dest)
	if err != nil {
		return err
	}
	victims, err := m.retentionPlan(id, old, info.Size(), s.BackupQuotaBytes)
	if err != nil {
		return err
	}
	if err := dest.Rename(tmp, name); err != nil {
		return err
	}
	// Publication only after the complete archive has been synced and verified.
	dir, err := dest.Open(".")
	if err != nil {
		return err
	}
	err = dir.Sync()
	dir.Close()
	if err != nil {
		return err
	}
	for _, v := range victims {
		if err := dest.Remove(v.Name); err != nil {
			return fmt.Errorf("new backup saved but retention failed: %w", err)
		}
	}
	return nil
}
func (m *Manager) ListBackups(id uint) ([]WorldBackup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.server(id); err != nil {
		return nil, err
	}
	root, err := m.backupRoot(id)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return listBackups(root)
}

func listBackups(root *os.Root) ([]WorldBackup, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(1001)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > 1000 {
		return nil, fmt.Errorf("%w: too many backup files", ErrInvalid)
	}
	out := make([]WorldBackup, 0, len(entries))
	for _, entry := range entries {
		if !backupPattern.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if regularWorldFile(info) {
			out = append(out, WorldBackup{entry.Name(), info.Size(), info.ModTime().UTC()})
		}
	}
	return out, nil
}
func (m *Manager) ReadBackup(id uint, name string, offset int64, transfers ...string) (WorldChunk, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.server(id); err != nil {
		return WorldChunk{}, err
	}
	if !backupPattern.MatchString(name) {
		return WorldChunk{}, ErrInvalid
	}
	root, err := m.backupRoot(id)
	if err != nil {
		return WorldChunk{}, err
	}
	defer root.Close()
	transfer := ""
	if len(transfers) > 0 {
		transfer = transfers[0]
		if len(transfer) != 36 || !transferPattern.MatchString(transfer) {
			return WorldChunk{}, ErrInvalid
		}
	}
	chunk, err := readChunk(root, name, offset, m.backupOptions.ArchiveLimit)
	if err == nil {
		m.rememberBackupRead(id, name, transfer, chunk, offset)
	}
	return chunk, err
}
func (m *Manager) RestoreBackup(id uint, name, confirm string) (domain.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.server(id)
	if err != nil {
		return domain.Job{}, err
	}
	if !backupPattern.MatchString(name) || confirm != name {
		return domain.Job{}, fmt.Errorf("%w: confirm the selected backup", ErrInvalid)
	}
	if m.closed || m.busy[id] || s.PID != 0 || s.State != "Stopped" || len(m.busy) >= 4 {
		return domain.Job{}, ErrConflict
	}
	if len(m.backupCancels) > 0 {
		return domain.Job{}, fmt.Errorf("%w: another backup or restore is using host disk capacity; retry when it finishes", ErrConflict)
	}
	return m.enqueueLocked(s, "Restore", func(ctx context.Context) error { return m.restore(ctx, id, name) })
}
func (m *Manager) restore(ctx context.Context, id uint, name string) error {
	current, close, err := m.openWorld(id)
	if err != nil {
		return err
	}
	defer close()
	backups, err := m.backupRoot(id)
	if err != nil {
		return err
	}
	defer backups.Close()
	info, err := checkedPath(backups, name, false)
	if err != nil {
		return err
	}
	if !regularWorldFile(info) || info.Size() > m.backupOptions.ArchiveLimit {
		return ErrInvalid
	}
	f, err := backups.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	archive, err := zip.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	if len(archive.File) > maxBackupEntries {
		return ErrInvalid
	}
	stage, err := os.MkdirTemp(m.root, fmt.Sprintf(".restore-%d-", id))
	if err != nil {
		return err
	}
	retain := false
	defer func() {
		if !retain {
			os.RemoveAll(stage)
		}
	}()
	target, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer target.Close()
	available, err := freeBackupBytes(target)
	if err != nil {
		return err
	}
	var needed uint64
	for _, entry := range archive.File {
		if entry.UncompressedSize64 > uint64(m.backupOptions.ExpandedLimit)-needed {
			return ErrInvalid
		}
		needed += entry.UncompressedSize64
	}
	for _, p := range []string{"server.jar", "eula.txt", "server.properties"} {
		info, err := checkedPath(current, p, false)
		if err != nil {
			return err
		}
		if !regularWorldFile(info) {
			return ErrInvalid
		}
		needed += uint64(info.Size())
	}
	if needed > uint64(available) {
		return fmt.Errorf("%w: insufficient disk space for staged restore", ErrInvalid)
	}
	m.installProgress(ctx, "Extracting into a separate recovery directory")
	// Managed host settings and verified distribution are not rewound by a world restore.
	for _, p := range []string{"server.jar", "eula.txt", "server.properties"} {
		info, err := checkedPath(current, p, false)
		if err != nil {
			return err
		}
		if !regularWorldFile(info) || info.Size() > m.backupOptions.ExpandedLimit {
			return ErrInvalid
		}
		in, err := current.Open(p)
		if err != nil {
			return err
		}
		err = writeRestoreFile(target, p, cancelReader{ctx, in}, info.Size())
		in.Close()
		if err != nil {
			return err
		}
	}
	var total uint64
	for i, entry := range archive.File {
		if i%32 == 0 {
			m.installProgress(ctx, fmt.Sprintf("Restoring %d of %d entries", i, len(archive.File)))
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		p := strings.TrimSuffix(entry.Name, "/")
		if _, err := worldPath(p, false); err != nil || managedPath(p) {
			return ErrInvalid
		}
		if entry.FileInfo().IsDir() {
			if err := target.MkdirAll(p, 0700); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > uint64(m.backupOptions.ExpandedLimit)-total {
			return ErrInvalid
		}
		total += entry.UncompressedSize64
		if err := target.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return err
		}
		src, err := entry.Open()
		if err != nil {
			return err
		}
		err = writeRestoreFile(target, p, cancelReader{ctx, src}, int64(entry.UncompressedSize64))
		ce := src.Close()
		if err != nil {
			return err
		}
		if ce != nil {
			return ce
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A complete, independently staged tree is swapped with one Linux rename.
	// Keep the entire prior tree for offline recovery rather than deleting it.
	if err := exchangeWorld(stage, m.directory(id)); err != nil {
		return err
	}
	retain = true
	return nil
}
func writeRestoreFile(root *os.Root, p string, src io.Reader, size int64) error {
	f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, size+1))
	if err == nil && n != size {
		err = ErrInvalid
	}
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	return ce
}

func verifyArchive(ctx context.Context, root *os.Root, name string) error {
	info, err := root.Stat(name)
	if err != nil {
		return err
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	for _, entry := range z.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		n, err := io.Copy(io.Discard, cancelReader{ctx, r})
		ce := r.Close()
		if err != nil {
			return err
		}
		if ce != nil {
			return ce
		}
		if uint64(n) != entry.UncompressedSize64 {
			return ErrInvalid
		}
	}
	return ctx.Err()
}
func (m *Manager) retentionPlan(id uint, old []WorldBackup, newSize, quota int64) ([]WorldBackup, error) {
	if quota == 0 {
		return nil, nil
	}
	if newSize > quota {
		return nil, fmt.Errorf("%w: new backup exceeds configured server quota", ErrInvalid)
	}
	total := newSize
	for _, b := range old {
		total += b.Size
	}
	sort.Slice(old, func(i, j int) bool {
		if old[i].CreatedAt.Equal(old[j].CreatedAt) {
			return old[i].Name < old[j].Name
		}
		return old[i].CreatedAt.Before(old[j].CreatedAt)
	})
	victims := []WorldBackup{}
	for _, b := range old {
		if total <= quota {
			break
		}
		if m.backupInUse(id, b.Name) {
			continue
		}
		total -= b.Size
		victims = append(victims, b)
	}
	if total > quota {
		return nil, fmt.Errorf("%w: quota cannot be met while backups are in use", ErrConflict)
	}
	return victims, nil
}

func cleanBackupTemps(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		entries, readErr := f.ReadDir(128)
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".tmp") || !backupPattern.MatchString(strings.TrimSuffix(name, ".tmp")) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if regularWorldFile(info) {
				if err := root.Remove(name); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
