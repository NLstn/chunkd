package minecraft

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
)

type BackupOptions struct {
	Root          string
	ArchiveLimit  int64
	ExpandedLimit int64
	custom        bool
}

type backupReadKey struct {
	id       uint
	name     string
	transfer string
}

type BackupSettings struct {
	Path               string
	QuotaBytes         int64
	UsedBytes          int64
	ArchiveLimitBytes  int64
	ExpandedLimitBytes int64
}

func (b *BackupOptions) configure(worldRoot string) error {
	if b.ArchiveLimit == 0 {
		b.ArchiveLimit = 64 << 30
	}
	if b.ExpandedLimit == 0 {
		b.ExpandedLimit = 256 << 30
	}
	if b.ArchiveLimit < 0 || b.ArchiveLimit > 1<<50 || b.ExpandedLimit < 0 || b.ExpandedLimit > 1<<50 {
		return ErrInvalid
	}
	if b.Root == "" {
		b.Root = filepath.Join(worldRoot, ".backups")
		return nil
	}
	if !filepath.IsAbs(b.Root) || filepath.Clean(b.Root) != b.Root {
		return fmt.Errorf("backup path must be an absolute clean path")
	}
	canonical, err := filepath.EvalSymlinks(b.Root)
	if err != nil || canonical != b.Root {
		return fmt.Errorf("backup path must be an existing directory without symlinks")
	}
	if b.Root == worldRoot || strings.HasPrefix(b.Root, worldRoot+string(os.PathSeparator)) || strings.HasPrefix(worldRoot, b.Root+string(os.PathSeparator)) || b.Root == "/" {
		return fmt.Errorf("custom backup directory must be separate from the server directory")
	}
	b.custom = true
	root, err := b.open(worldRoot)
	if err != nil {
		return err
	}
	return root.Close()
}

func (b BackupOptions) open(worldRoot string) (*os.Root, error) {
	if !b.custom {
		root, err := os.OpenRoot(worldRoot)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		if err := root.Mkdir(".backups", 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		info, err := root.Lstat(".backups")
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe backup directory")
		}
		return root.OpenRoot(".backups")
	}
	canonical, err := filepath.EvalSymlinks(b.Root)
	if err != nil || canonical != b.Root {
		return nil, fmt.Errorf("configured backup directory unavailable")
	}
	root, err := os.OpenRoot(b.Root)
	if err != nil {
		return nil, err
	}
	// The marker must be explicitly installed on the intended mounted disk. If
	// the mount disappears, do not create an alternate backup directory.
	info, err := root.Lstat(".chunkd-backup-root")
	if err != nil || !regularWorldFile(info) {
		root.Close()
		return nil, fmt.Errorf("configured backup directory unavailable: missing .chunkd-backup-root marker")
	}
	return root, nil
}

func (m *Manager) BackupSettings(id uint) (BackupSettings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.server(id)
	if err != nil {
		return BackupSettings{}, err
	}
	root, err := m.backupRoot(id)
	if err != nil {
		return BackupSettings{}, err
	}
	defer root.Close()
	list, err := listBackups(root)
	if err != nil {
		return BackupSettings{}, err
	}
	var used int64
	for _, b := range list {
		used += b.Size
	}
	return BackupSettings{filepath.Join(m.backupOptions.Root, fmt.Sprint(id)), s.BackupQuotaBytes, used, m.backupOptions.ArchiveLimit, m.backupOptions.ExpandedLimit}, nil
}

func (m *Manager) SetBackupQuota(id uint, quota int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.server(id); err != nil {
		return err
	}
	if quota < 0 || quota > 1<<50 {
		return ErrInvalid
	}
	if m.busy[id] || m.closed {
		return ErrConflict
	}
	return m.db.Model(&domain.Server{}).Where("id = ?", id).Update("backup_quota_bytes", quota).Error
}

func (m *Manager) rememberBackupRead(id uint, name, transfer string, chunk WorldChunk, offset int64) {
	now := time.Now()
	for k, expiry := range m.backupReads {
		if !expiry.After(now) {
			delete(m.backupReads, k)
		}
	}
	key := backupReadKey{id, name, transfer}
	if offset+int64(FileChunk) >= chunk.Total {
		delete(m.backupReads, key)
		return
	}
	m.backupReads[key] = now.Add(10 * time.Minute)
}
func (m *Manager) backupInUse(id uint, name string) bool {
	now := time.Now()
	for k, expiry := range m.backupReads {
		if !expiry.After(now) {
			delete(m.backupReads, k)
			continue
		}
		if k.id == id && k.name == name {
			return true
		}
	}
	return false
}
func (m *Manager) CancelBackupJob(id uint, jobID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var j domain.Job
	if err := m.db.First(&j, "id = ? AND server_id = ?", jobID, id).Error; err != nil {
		return ErrInvalid
	}
	cancel, ok := m.backupCancels[j.ID]
	if !ok {
		return ErrConflict
	}
	cancel()
	return nil
}
