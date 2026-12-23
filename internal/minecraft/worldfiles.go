package minecraft

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
)

const FileChunk = 256 << 10
const MaxWorldFile = 64 << 20

type WorldEntry struct {
	Name      string
	Directory bool
	Size      int64
	Managed   bool
}
type WorldChunk struct {
	Data     string
	Total    int64
	Modified time.Time
}

// Stopped-world access is serialized with lifecycle operations, and uses the
// same directory lock as the process supervisor on Linux.
func (m *Manager) openStopped(id uint) (*os.Root, func(), error) {
	s, err := m.server(id)
	if err != nil {
		return nil, nil, err
	}
	if m.closed || m.busy[id] || s.PID != 0 || s.State != "Stopped" {
		return nil, nil, fmt.Errorf("%w: stop the server first", ErrConflict)
	}
	return m.openWorld(id)
}
func (m *Manager) openWorld(id uint) (*os.Root, func(), error) {
	dir := m.directory(id)
	lease, _, err := lockWorld(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: server directory unavailable", ErrConflict)
	}
	if lease == nil {
		return nil, nil, fmt.Errorf("%w: world filesystem operations require Linux", ErrConflict)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		lease.Close()
		return nil, nil, err
	}
	return root, func() { root.Close(); lease.Close() }, nil
}
func managedPath(p string) bool {
	first, _, _ := strings.Cut(p, "/")
	return first == "server.jar" || first == "server.properties" || first == "eula.txt" || strings.HasPrefix(first, ".chunkd-")
}
func worldPath(p string, allowRoot bool) (string, error) {
	if allowRoot && p == "" {
		return ".", nil
	}
	if p == "." || !fs.ValidPath(p) || len(p) > 1024 || strings.ContainsAny(p, "\\\x00\r\n") {
		return "", fmt.Errorf("%w: invalid relative path", ErrInvalid)
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".chunkd-") {
			return "", fmt.Errorf("%w: reserved path", ErrInvalid)
		}
	}
	return p, nil
}

// Reject links and special files at every existing path component. os.Root
// still enforces the actual containment during file operations.
func checkedPath(root *os.Root, p string, allowMissing bool) (fs.FileInfo, error) {
	var info fs.FileInfo
	parts := strings.Split(p, "/")
	for i := range parts {
		rel := strings.Join(parts[:i+1], "/")
		var err error
		info, err = root.Lstat(rel)
		if err != nil {
			if allowMissing && i == len(parts)-1 && os.IsNotExist(err) {
				return nil, nil
			}
			return nil, fmt.Errorf("%w: path unavailable", ErrInvalid)
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !regularWorldFile(info)) || i < len(parts)-1 && !info.IsDir() {
			return nil, fmt.Errorf("%w: unsupported file type", ErrInvalid)
		}
	}
	return info, nil
}
func (m *Manager) ListWorld(id uint, p string) ([]WorldEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := worldPath(p, true)
	if err != nil {
		return nil, err
	}
	root, close, err := m.openStopped(id)
	if err != nil {
		return nil, err
	}
	defer close()
	info, err := checkedPath(root, p, false)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrInvalid
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(1001)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > 1000 {
		return nil, fmt.Errorf("%w: directory has more than 1000 entries", ErrInvalid)
	}
	result := make([]WorldEntry, 0, len(entries))
	for _, entry := range entries {
		rel := path.Join(p, entry.Name())
		if strings.HasPrefix(entry.Name(), ".chunkd-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if info.IsDir() || regularWorldFile(info) {
			result = append(result, WorldEntry{entry.Name(), info.IsDir(), info.Size(), managedPath(rel)})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Directory != result[j].Directory {
			return result[i].Directory
		}
		return result[i].Name < result[j].Name
	})
	return result, nil
}
func readChunk(root *os.Root, p string, offset int64, max int64) (WorldChunk, error) {
	info, err := checkedPath(root, p, false)
	if err != nil {
		return WorldChunk{}, err
	}
	if !regularWorldFile(info) || info.Size() > max || offset < 0 || offset > info.Size() {
		return WorldChunk{}, ErrInvalid
	}
	f, err := root.Open(p)
	if err != nil {
		return WorldChunk{}, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !regularWorldFile(info) || info.Size() > max || offset > info.Size() {
		return WorldChunk{}, ErrInvalid
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return WorldChunk{}, err
	}
	b, err := io.ReadAll(io.LimitReader(f, FileChunk))
	if err != nil {
		return WorldChunk{}, err
	}
	return WorldChunk{base64.StdEncoding.EncodeToString(b), info.Size(), info.ModTime().UTC()}, nil
}
func (m *Manager) ReadWorld(id uint, p string, offset int64) (WorldChunk, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := worldPath(p, false)
	if err != nil {
		return WorldChunk{}, err
	}
	root, close, err := m.openStopped(id)
	if err != nil {
		return WorldChunk{}, err
	}
	defer close()
	return readChunk(root, p, offset, MaxWorldFile)
}
func (m *Manager) MakeWorldDir(id uint, p string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := worldPath(p, false)
	if err != nil || managedPath(p) {
		return ErrInvalid
	}
	root, close, err := m.openStopped(id)
	if err != nil {
		return err
	}
	defer close()
	info, err := checkedPath(root, p, true)
	if err != nil {
		return err
	}
	if info != nil {
		return ErrConflict
	}
	return root.Mkdir(p, 0700)
}

type uploadMeta struct {
	Path, Token, ExpectedModified string
	Total                         int64
	Replace                       bool
	Started                       time.Time
}

func (m *Manager) UploadWorld(id uint, p, token, data, expectedModified string, offset, total int64, replace bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := worldPath(p, false)
	if err != nil || managedPath(p) || len(token) != 36 || strings.ContainsAny(token, "/\\") || offset < 0 || total < 0 || total > MaxWorldFile || len(data) > base64.StdEncoding.EncodedLen(FileChunk) {
		return ErrInvalid
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(b) > FileChunk || offset > total || int64(len(b)) > total-offset || (len(b) == 0 && total != 0) {
		return ErrInvalid
	}
	root, close, err := m.openStopped(id)
	if err != nil {
		return err
	}
	defer close()
	target, err := checkedPath(root, p, true)
	if err != nil {
		return err
	}
	if replace {
		version, err := time.Parse(time.RFC3339Nano, expectedModified)
		if err != nil || target == nil || !regularWorldFile(target) || !target.ModTime().Equal(version) {
			return fmt.Errorf("%w: file changed since it was opened; reload before editing", ErrConflict)
		}
	} else if target != nil || expectedModified != "" {
		return ErrConflict
	}
	// One pending upload per world. Staged data is never exposed by the file manager.
	const tmp = ".chunkd-upload.tmp"
	const meta = ".chunkd-upload.json"
	if offset == 0 {
		// A new explicit upload supersedes an unfinished one.
		for _, n := range []string{tmp, meta} {
			if info, e := root.Lstat(n); e == nil {
				if !regularWorldFile(info) {
					return ErrConflict
				}
				if e = root.Remove(n); e != nil {
					return e
				}
			} else if !os.IsNotExist(e) {
				return e
			}
		}
		f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		f.Close()
		mf, e := root.OpenFile(meta, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		e = json.NewEncoder(mf).Encode(uploadMeta{p, token, expectedModified, total, replace, time.Now()})
		ce := mf.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	mf, err := root.Open(meta)
	if err != nil {
		return ErrConflict
	}
	mi, err := mf.Stat()
	if err != nil || !regularWorldFile(mi) || mi.Size() > 4096 {
		mf.Close()
		return ErrConflict
	}
	var u uploadMeta
	err = json.NewDecoder(io.LimitReader(mf, 4096)).Decode(&u)
	mf.Close()
	if err != nil || u.Path != p || u.Token != token || u.ExpectedModified != expectedModified || u.Total != total || u.Replace != replace || time.Since(u.Started) > time.Hour {
		return ErrConflict
	}
	info, err := root.Lstat(tmp)
	if err != nil || !regularWorldFile(info) || info.Size() != offset {
		return ErrConflict
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if offset+int64(len(b)) != total {
		return nil
	}
	if !replace {
		if err = renameWorldNoReplace(root, tmp, p); err != nil {
			return err
		}
	} else {
		if err = root.Rename(tmp, p); err != nil {
			return err
		}
	}
	return root.Remove(meta)
}
func (m *Manager) CreateBackup(id uint) (domain.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.server(id)
	if err != nil {
		return domain.Job{}, err
	}
	if m.closed || m.busy[id] || s.PID != 0 || s.State != "Stopped" || len(m.busy) >= 4 {
		return domain.Job{}, ErrConflict
	}
	if len(m.backupCancels) > 0 {
		return domain.Job{}, fmt.Errorf("%w: another backup or restore is using host disk capacity; retry when it finishes", ErrConflict)
	}
	return m.enqueueLocked(s, "Backup", func(ctx context.Context) error { return m.backup(ctx, id) })
}

// Rename a regular unmanaged file without replacing an existing target.
func (m *Manager) RenameWorld(id uint, p, newPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := worldPath(p, false)
	if err != nil || managedPath(p) {
		return ErrInvalid
	}
	newPath, err = worldPath(newPath, false)
	if err != nil || managedPath(newPath) {
		return ErrInvalid
	}
	if path.Dir(p) != path.Dir(newPath) || p == newPath {
		return ErrInvalid
	}
	root, close, err := m.openStopped(id)
	if err != nil {
		return err
	}
	defer close()
	info, err := checkedPath(root, p, false)
	if err != nil {
		return err
	}
	if !regularWorldFile(info) {
		return ErrInvalid
	}
	target, err := checkedPath(root, newPath, true)
	if err != nil {
		return err
	}
	if target != nil {
		return ErrConflict
	}
	return renameWorldNoReplace(root, p, newPath)
}

// Remove only an explicitly confirmed regular unmanaged file.
func (m *Manager) RemoveWorld(id uint, p, confirm string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := worldPath(p, false)
	if err != nil || managedPath(p) || confirm != p {
		return ErrInvalid
	}
	root, close, err := m.openStopped(id)
	if err != nil {
		return err
	}
	defer close()
	info, err := checkedPath(root, p, false)
	if err != nil {
		return err
	}
	if !regularWorldFile(info) {
		return ErrInvalid
	}
	return root.Remove(p)
}
