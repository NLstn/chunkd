//go:build linux

package minecraft

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func TestBackupQuotaExternalRootRetention(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "external")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, ".chunkd-backup-root"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(filepath.Join(dir, "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	defer conn.Close()
	m, err := New(db, dir, BackupOptions{Root: dest, ArchiveLimit: 1 << 20, ExpandedLimit: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	s := domain.Server{Name: "fixture", State: "Stopped", Port: 25569}
	if err := db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	s2 := domain.Server{Name: "second", State: "Stopped", Port: 25570}
	if err := db.Create(&s2).Error; err != nil {
		t.Fatal(err)
	}
	for _, server := range []domain.Server{s, s2} {
		world := m.directory(server.ID)
		if err := os.MkdirAll(world, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"server.jar", "eula.txt", "server.properties", "level.dat"} {
			if err := os.WriteFile(filepath.Join(world, name), []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if server.ID == s.ID {
			data := make([]byte, FileChunk+32)
			if _, err := rand.Read(data); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(world, "chunked.dat"), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := m.backup(context.Background(), server.ID); err != nil {
			t.Fatal(err)
		}
	}
	first, err := m.ListBackups(s.ID)
	if err != nil || len(first) != 1 {
		t.Fatalf("first: %v %v", first, err)
	}
	backupDir := filepath.Join(dest, fmt.Sprint(s.ID))
	stale := filepath.Join(backupDir, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.zip.tmp")
	unrelated := filepath.Join(backupDir, "owner-note.tmp")
	for _, p := range []string{stale, unrelated} {
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SetBackupQuota(s.ID, first[0].Size); err != nil {
		t.Fatal(err)
	}
	if err := m.backup(context.Background(), s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale unpublished archive not cleaned")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal("unrelated file removed")
	}
	last, err := m.ListBackups(s.ID)
	if err != nil || len(last) != 1 || last[0].Name == first[0].Name {
		t.Fatalf("retention: %v %v", last, err)
	}
	second, err := m.ListBackups(s2.ID)
	if err != nil || len(second) != 1 {
		t.Fatalf("other server: %v %v", second, err)
	}
	token1 := "12345678-1234-1234-1234-123456789abc"
	token2 := "12345678-1234-1234-1234-123456789abd"
	for _, token := range []string{token1, token2} {
		if _, err := m.ReadBackup(s.ID, last[0].Name, 0, token); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.ReadBackup(s.ID, last[0].Name, FileChunk, token1); err != nil {
		t.Fatal(err)
	}
	if err := m.backup(context.Background(), s.ID); err == nil {
		t.Fatal("pruned in-use backup after different transfer finished")
	}
	if _, err := m.ReadBackup(s.ID, last[0].Name, FileChunk, token2); err != nil {
		t.Fatal(err)
	}
	if m.backupInUse(s.ID, last[0].Name) {
		t.Fatal("completed transfers retained lease")
	}
	if _, err := m.ReadBackup(s2.ID, second[0].Name, 0); err != nil {
		t.Fatal(err)
	}
	if m.backupInUse(s2.ID, second[0].Name) {
		t.Fatal("complete small read retained lease")
	}
	if err := m.SetBackupQuota(s.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := m.backup(context.Background(), s.ID); err == nil {
		t.Fatal("accepted over-quota backup")
	}
	kept, err := m.ListBackups(s.ID)
	if err != nil || len(kept) != 1 || kept[0].Name != last[0].Name {
		t.Fatalf("lost prior backup %v %v", kept, err)
	}
	if err := m.SetBackupQuota(s.ID, 0); err != nil {
		t.Fatal(err)
	}
	// Tight configured caps must fail safely and preserve the existing backup.
	archiveLimit := m.backupOptions.ArchiveLimit
	m.backupOptions.ArchiveLimit = 5
	if err := m.backup(context.Background(), s.ID); err == nil {
		t.Fatal("configured compressed size limit ignored")
	}
	m.backupOptions.ArchiveLimit = archiveLimit
	expandedLimit := m.backupOptions.ExpandedLimit
	m.backupOptions.ExpandedLimit = 1
	if err := m.restore(context.Background(), s.ID, last[0].Name); err == nil {
		t.Fatal("configured expanded size limit ignored")
	}
	if got, err := os.ReadFile(filepath.Join(m.directory(s.ID), "level.dat")); err != nil || string(got) != "fixture" {
		t.Fatal("failed restore displaced world")
	}
	m.backupOptions.ExpandedLimit = expandedLimit
	before, _ := filepath.Glob(filepath.Join(m.root, ".restore-*"))
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.restore(cancelled, s.ID, last[0].Name); err == nil {
		t.Fatal("cancelled restore accepted")
	}
	after, _ := filepath.Glob(filepath.Join(m.root, ".restore-*"))
	if len(before) != len(after) {
		t.Fatalf("cancelled staging leaked: %v", after)
	}
	if err := m.restore(context.Background(), s.ID, last[0].Name); err != nil {
		t.Fatal(err)
	}
	if err := m.SetBackupQuota(s.ID, 1); err != nil {
		t.Fatal(err)
	}
	settings, err := m.BackupSettings(s.ID)
	if err != nil || settings.QuotaBytes != 1 || settings.UsedBytes != last[0].Size || filepath.Dir(settings.Path) != dest {
		t.Fatalf("settings: %+v %v", settings, err)
	}
	if err := os.Remove(filepath.Join(dest, ".chunkd-backup-root")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ListBackups(s.ID); err == nil {
		t.Fatal("silently accepted missing mount marker")
	}
}

// Run on a dedicated Linux CI runner with enough space, not alongside local
// tests on small tmpfs workspaces.
func TestMultiGiBBackupRestore(t *testing.T) {
	if os.Getenv("CHUNKD_TEST_LARGE_BACKUP") != "1" {
		t.Skip("requires dedicated large-fixture runner")
	}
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
	s := domain.Server{Name: "large fixture", State: "Stopped", Port: 25569}
	if err := db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	world := m.directory(s.ID)
	if err := os.MkdirAll(world, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server.jar", "eula.txt", "server.properties"} {
		if err := os.WriteFile(filepath.Join(world, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Sparse zeros cross the previous expanded limit without allocating the source
	// blocks; random bytes independently cross the previous compressed limit.
	zeros, err := os.Create(filepath.Join(world, "zeros.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if err := zeros.Truncate((2 << 30) + 1); err != nil {
		t.Fatal(err)
	}
	if err := zeros.Close(); err != nil {
		t.Fatal(err)
	}
	random, err := os.Create(filepath.Join(world, "random.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(random, rand.Reader, 260<<20); err != nil {
		t.Fatal(err)
	}
	if err := random.Close(); err != nil {
		t.Fatal(err)
	}
	digest := func(path string) [32]byte {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			t.Fatal(err)
		}
		return [32]byte(h.Sum(nil))
	}
	want := digest(filepath.Join(world, "random.dat"))
	if err := m.backup(context.Background(), s.ID); err != nil {
		t.Fatal(err)
	}
	list, err := m.ListBackups(s.ID)
	if err != nil || len(list) != 1 || list[0].Size <= 256<<20 {
		t.Fatalf("expected archive larger than old limit: %v %v", list, err)
	}
	if err := m.restore(context.Background(), s.ID, list[0].Name); err != nil {
		t.Fatal(err)
	}
	if digest(filepath.Join(world, "random.dat")) != want {
		t.Fatal("restored random data mismatch")
	}
	restored, err := os.Open(filepath.Join(world, "zeros.dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for _, off := range []int64{0, 1 << 30, 2 << 30} {
		buf := []byte{1}
		if _, err := restored.ReadAt(buf, off); err != nil || buf[0] != 0 {
			t.Fatal("restored sparse data mismatch")
		}
	}
	for _, tc := range []struct {
		name string
		size int64
	}{{"zeros.dat", (2 << 30) + 1}, {"random.dat", 260 << 20}} {
		info, err := os.Stat(filepath.Join(world, tc.name))
		if err != nil || info.Size() != tc.size {
			t.Fatalf("restored size: %v %v", info, err)
		}
	}
}

func TestCancelBackupJobIsScoped(t *testing.T) {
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
	if err := db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	job, err := m.enqueueLocked(s, "Backup", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	other := domain.Server{Name: "other", State: "Stopped", Port: 25570}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateBackup(other.ID); err == nil {
		t.Fatal("concurrent backup admitted")
	}
	name := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.zip"
	if _, err := m.RestoreBackup(other.ID, name, name); err == nil {
		t.Fatal("concurrent restore admitted")
	}
	if err := m.CancelBackupJob(s.ID+1, int64(job.ID)); err == nil {
		t.Fatal("cross-server cancellation accepted")
	}
	if err := m.CancelBackupJob(s.ID, int64(job.ID)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var current domain.Job
		if err := db.First(&current, job.ID).Error; err != nil {
			t.Fatal(err)
		}
		if current.State == "Failed" {
			if current.Message != context.Canceled.Error() {
				t.Fatal(current.Message)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("cancellation did not finish")
}
