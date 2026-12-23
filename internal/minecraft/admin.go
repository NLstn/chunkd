package minecraft

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/javaruntime"
	"gorm.io/gorm"
)

type HostConfig struct {
	Name, JavaPath string
	MemoryMB, Port int64
}

func (m *Manager) editableServer(id uint) (domain.Server, error) {
	s, err := m.server(id)
	if err != nil {
		return s, err
	}
	if m.closed || m.busy[id] || s.PID != 0 || !oneOf(s.State, "Stopped", "Crashed", "Failed") {
		return s, fmt.Errorf("%w: stop the server and wait for pending jobs", ErrConflict)
	}
	return s, nil
}

func (m *Manager) stoppedRoot(s domain.Server) (*os.File, error) {
	lease, _, err := lockWorld(m.directory(s.ID))
	if errors.Is(err, os.ErrNotExist) && s.State == "Failed" {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: cannot establish exclusive directory ownership: %v", ErrConflict, err)
	}
	if lease == nil {
		return nil, fmt.Errorf("%w: directory ownership requires Linux", ErrConflict)
	}
	return lease, nil
}

func (m *Manager) UpdateHostConfig(ctx context.Context, id uint, c HostConfig) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 100 || strings.ContainsAny(c.Name, "\r\n\x00") || c.MemoryMB < 512 || c.MemoryMB > 65536 || c.Port < 1024 || c.Port > 65535 {
		return fmt.Errorf("%w: check name, memory (512–65536 MiB) and port (1024–65535)", ErrInvalid)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.editableServer(id)
	if err != nil {
		return err
	}
	if _, err = javaruntime.Validate(ctx, c.JavaPath, s.RequiredJava); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var count int64
	if err = m.db.Model(&domain.Server{}).Where("port = ? AND id <> ?", c.Port, id).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: port already assigned", ErrConflict)
	}
	lease, err := m.stoppedRoot(s)
	if err != nil {
		return err
	}
	if lease != nil {
		defer lease.Close()
	}
	// The database is the authoritative port assignment. The next launch
	// materializes it into server.properties before forking. No partial cross-store
	// configuration can be used to launch a process after a daemon crash.
	return m.db.Model(&domain.Server{}).Where("id = ?", id).Updates(map[string]any{"name": c.Name, "java_path": c.JavaPath, "memory_mb": c.MemoryMB, "port": c.Port}).Error
}

// rewriteAssignedPort preserves comments, empty lines, line endings and
// unrelated values byte-for-byte. Canonical Java properties support '=', ':'
// and whitespace separators. Escaped keys and line continuations need host
// review rather than risking a second, ambiguous port assignment.
func rewriteAssignedPort(b []byte, port int64) (string, error) {
	var out strings.Builder
	found := false
	value := strconv.FormatInt(port, 10)
	for _, raw := range strings.SplitAfter(string(b), "\n") {
		ending := ""
		line := raw
		if strings.HasSuffix(line, "\n") {
			ending = "\n"
			line = strings.TrimSuffix(line, "\n")
			if strings.HasSuffix(line, "\r") {
				ending = "\r\n"
				line = strings.TrimSuffix(line, "\r")
			}
		}
		if strings.ContainsRune(line, '\r') {
			return "", fmt.Errorf("%w: properties with bare CR line endings need host review", ErrInvalid)
		}
		trimmed := strings.TrimLeft(line, " \t\f")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			out.WriteString(raw)
			continue
		}
		if (len(line)-len(strings.TrimRight(line, "\\")))%2 != 0 {
			return "", fmt.Errorf("%w: properties with line continuations need host review", ErrInvalid)
		}
		keyEnd := strings.IndexAny(trimmed, " \t\f=:")
		if keyEnd < 0 {
			keyEnd = len(trimmed)
		}
		key := trimmed[:keyEnd]
		if strings.ContainsRune(key, '\\') {
			return "", fmt.Errorf("%w: properties with escaped keys need host review", ErrInvalid)
		}
		if key != "server-port" {
			out.WriteString(raw)
			continue
		}
		found = true
		rest := trimmed[keyEnd:]
		afterWhitespace := strings.TrimLeft(rest, " \t\f")
		prefixLength := len(rest) - len(afterWhitespace)
		if strings.HasPrefix(afterWhitespace, "=") || strings.HasPrefix(afterWhitespace, ":") {
			afterWhitespace = afterWhitespace[1:]
			prefixLength++
			prefixLength += len(afterWhitespace) - len(strings.TrimLeft(afterWhitespace, " \t\f"))
		}
		out.WriteString(line[:len(line)-len(trimmed)+keyEnd+prefixLength])
		if prefixLength == 0 {
			out.WriteByte('=')
		}
		out.WriteString(value)
		out.WriteString(ending)
	}
	if !found {
		ending := "\n"
		if strings.Contains(string(b), "\r\n") {
			ending = "\r\n"
		}
		if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
			out.WriteString(ending)
		}
		fmt.Fprintf(&out, "server-port=%s%s", value, ending)
	}
	return out.String(), nil
}

func (m *Manager) materializePort(s domain.Server) error {
	root, b, err := m.properties(s.ID)
	if err != nil {
		return err
	}
	defer root.Close()
	out, err := rewriteAssignedPort(b, s.Port)
	if err != nil {
		return err
	}
	if out == string(b) {
		return nil
	}
	temporary := ".chunkd-port-" + rand.Text() + ".tmp"
	f, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, err = io.WriteString(f, out)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(temporary, "server.properties")
}

func removedName(id uint) string { return ".removed-" + strconv.FormatUint(uint64(id), 10) }

// RemoveServer unregisters the server and frees its port. Move the directory
// into a private, retained archive first so user worlds aren't lost if the
// database operation fails. On restart a staged removal is rolled back when
// the database row still exists. Backups and job history are intentionally kept.
func (m *Manager) RemoveServer(id uint, confirmation string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.editableServer(id)
	if err != nil {
		return err
	}
	if confirmation != s.Name {
		return fmt.Errorf("%w: enter the exact server name to confirm removal", ErrInvalid)
	}
	lease, err := m.stoppedRoot(s)
	if err != nil {
		return err
	}
	if lease != nil {
		defer lease.Close()
	}
	root, err := os.OpenRoot(m.root)
	if err != nil {
		return err
	}
	defer root.Close()
	name := strconv.FormatUint(uint64(id), 10)
	archived := removedName(id)
	if _, err = root.Lstat(archived); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: existing removal archive requires host review", ErrConflict)
	}
	if lease != nil {
		if err = root.Rename(name, archived); err != nil {
			return err
		}
	}
	result := m.db.Delete(&domain.Server{}, id)
	if result.Error != nil || result.RowsAffected != 1 {
		if lease != nil {
			if rollback := root.Rename(archived, name); rollback != nil {
				return fmt.Errorf("remove aborted; directory retained for startup recovery: %w", rollback)
			}
		}
		if result.Error != nil {
			return result.Error
		}
		return ErrConflict
	}
	return nil
}

func (m *Manager) recoverRemovals(tx *gorm.DB) error {
	root, err := os.OpenRoot(m.root)
	if err != nil {
		return err
	}
	defer root.Close()
	var ids []uint
	if err = tx.Model(&domain.Server{}).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		archive := removedName(id)
		info, err := root.Lstat(archive)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe removal archive for server %d", id)
		}
		name := strconv.FormatUint(uint64(id), 10)
		if _, err = root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("both server directory and staged removal exist for %d; host review required", id)
		}
		if err = root.Rename(archive, name); err != nil {
			return err
		}
	}
	return nil
}
