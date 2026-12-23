package minecraft

import (
	"errors"
	"fmt"

	"github.com/NLstn/chunkd/internal/domain"
	"gorm.io/gorm"
)

var errWorldBusy = errors.New("server directory is locked; verify the previous server on the host and stop it safely before retrying")

// Keep launch identity out of the public OData Server type.
type interruptedServer struct {
	ID              uint
	State           string
	LaunchDirectory string
}

func interrupted(tx *gorm.DB) *gorm.DB {
	return tx.Model(&domain.Server{}).Select("id", "state", "launch_directory")
}

func (m *Manager) recoverInterrupted(tx *gorm.DB) error {
	var servers []interruptedServer
	if err := interrupted(tx).Where("state IN ?", []string{"Starting", "Running", "Stopping", "Unknown"}).Find(&servers).Error; err != nil {
		return err
	}
	for _, s := range servers {
		if _, err := m.reconcile(tx, s); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) reconcile(tx *gorm.DB, s interruptedServer) (string, error) {
	lease, identity, err := lockWorld(m.directory(s.ID))
	if lease != nil {
		defer lease.Close()
	}
	var reason string
	switch {
	case s.LaunchDirectory == "":
		reason = "No launch lock was recorded. Verify the server offline before resetting its state."
	case errors.Is(err, errWorldBusy):
		reason = err.Error()
	case err != nil || lease == nil:
		reason = "Cannot check the server directory lock. Verify host permissions and recheck on Linux."
	case identity != s.LaunchDirectory:
		reason = "The server directory has changed. Verify the original directory and process offline."
	}
	values := map[string]any{"state": "Unknown", "last_error": reason}
	if reason == "" {
		values = map[string]any{"state": "Stopped", "pid": 0, "last_error": "", "launch_directory": ""}
	}
	result := tx.Model(&domain.Server{}).Where("id = ? AND state = ? AND launch_directory = ?", s.ID, s.State, s.LaunchDirectory).Updates(values)
	if result.Error == nil && result.RowsAffected == 0 {
		return "", ErrConflict
	}
	return reason, result.Error
}

// Recheck only releases a blocked record. It never signals or adopts a PID.
func (m *Manager) Recheck(id uint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == 0 || m.closed || m.busy[id] {
		return ErrConflict
	}
	var s interruptedServer
	if err := interrupted(m.db).Where("id = ? AND state = ?", id, "Unknown").Take(&s).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrConflict
		}
		return err
	}
	reason, err := m.reconcile(m.db, s)
	if err != nil {
		return err
	}
	if reason != "" {
		return fmt.Errorf("%w: %s", ErrConflict, reason)
	}
	return nil
}
