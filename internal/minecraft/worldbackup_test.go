//go:build linux

package minecraft

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/storage"
)

func TestBackupLockCancellationAndLimits(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	defer conn.Close()
	m, err := New(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	s := domain.Server{Name: "fixture", State: "Stopped", Port: 25569}
	if err = db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	world := m.directory(s.ID)
	if err = os.MkdirAll(world, 0700); err != nil {
		t.Fatal(err)
	}
	lease, _, err := lockWorld(world)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.backup(context.Background(), s.ID); err == nil {
		t.Fatal("backup while world locked")
	}
	lease.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = m.backup(ctx, s.ID); err == nil {
		t.Fatal("cancelled backup accepted")
	}
	backups, err := m.ListBackups(s.ID)
	if err != nil || len(backups) != 0 {
		t.Fatal("partial backup published")
	}
	var output bytes.Buffer
	writer := limitedWriter{w: &output, left: 2}
	if _, err = writer.Write([]byte("abcd")); err == nil || output.Len() != 0 {
		t.Fatal("archive cap not enforced")
	}
}
