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
	"strconv"
	"strings"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
)

const maxBackupArchive = 256 << 20
const maxBackupExpanded = 2 << 30
const maxBackupEntries = 100000

type WorldBackup struct {
	Name      string
	Size      int64
	CreatedAt time.Time
}

var backupPattern = regexp.MustCompile(`^[a-f0-9]{32}\.zip$`)

func backupName() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]) + ".zip", err
}

func (m *Manager) backupRoot(id uint) (*os.Root, error) {
	base, err := os.OpenRoot(m.root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	for _, p := range []string{".backups", filepath.Join(".backups", strconv.FormatUint(uint64(id), 10))} {
		if err := base.Mkdir(p, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		i, err := base.Lstat(p)
		if err != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe backup directory")
		}
	}
	return base.OpenRoot(filepath.Join(".backups", strconv.FormatUint(uint64(id), 10)))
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
		return 0, fmt.Errorf("%w: archive exceeds 256 MiB", ErrInvalid)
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
	zw := zip.NewWriter(&limitedWriter{f, maxBackupArchive})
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
		if !regularWorldFile(info) || info.Size() > maxBackupExpanded-total {
			return fmt.Errorf("%w: unsupported file or backup exceeds 2 GiB", ErrInvalid)
		}
		total += info.Size()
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
	return dest.Rename(tmp, name)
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
func (m *Manager) ReadBackup(id uint, name string, offset int64) (WorldChunk, error) {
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
	return readChunk(root, name, offset, maxBackupArchive)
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
	if !regularWorldFile(info) || info.Size() > maxBackupArchive {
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
	// Managed host settings and verified distribution are not rewound by a world restore.
	for _, p := range []string{"server.jar", "eula.txt", "server.properties"} {
		info, err := checkedPath(current, p, false)
		if err != nil {
			return err
		}
		if !regularWorldFile(info) || info.Size() > maxBackupExpanded {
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
	for _, entry := range archive.File {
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
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > maxBackupExpanded-total {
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
