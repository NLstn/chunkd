package minecraft

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/storage"
	"github.com/NLstn/chunkd/internal/testutil"
)

func TestDaemonCrash(t *testing.T) {
	if dir := os.Getenv("CHUNKD_TEST_CRASH_DIR"); dir != "" {
		db, err := storage.Open(filepath.Join(dir, "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		m, err := New(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Downloads = fixtureDownloads{}
		job, err := m.Create(t.Context(), CreateInput{Name: "Crash", Software: "vanilla", Version: "1.21.11", JavaPath: os.Getenv("CHUNKD_JAVA_PATHS"), MemoryMB: 512, Port: 25565, EULAAccepted: true})
		if err != nil {
			t.Fatal(err)
		}
		awaitJob(t, m, job.ID)
		if err := os.WriteFile(filepath.Join(m.directory(job.ServerID), "fixture-mode"), []byte("survive-daemon"), 0600); err != nil {
			t.Fatal(err)
		}
		start, err := m.Action(job.ServerID, "Start")
		if err != nil {
			t.Fatal(err)
		}
		awaitJob(t, m, start.ID)
		awaitServer(t, m, job.ServerID, "Running")
		os.Exit(23) // No shutdown hooks, no opportunity to signal the child.
	}

	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonCrash$")
	cmd.Env = append(os.Environ(), "CHUNKD_TEST_CRASH_DIR="+dir, "CHUNKD_JAVA_PATHS="+testutil.FakeJava(t))
	if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 23 {
		t.Fatalf("crash helper: %v %s", err, out)
	}
	db, err := storage.Open(filepath.Join(dir, "test.db"))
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
	s := awaitServer(t, m, 1, "Unknown")
	if s.PID == 0 || !errors.Is(m.Recheck(1), ErrConflict) {
		t.Fatal("lost track of live orphan")
	}
	for _, action := range []string{"Start", "Stop", "Restart"} {
		if _, err := m.Action(1, action); !errors.Is(err, ErrConflict) {
			t.Fatalf("%s allowed on unowned process: %v", action, err)
		}
	}
	if err := os.Remove(filepath.Join(m.directory(1), "fixture-mode")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		err := m.Recheck(1)
		if err == nil {
			break
		}
		if !errors.Is(err, ErrConflict) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s := awaitServer(t, m, 1, "Stopped"); s.PID != 0 || s.LastError != "" {
		t.Fatalf("stale recovery data: %+v", s)
	}
}

func TestRecoveryRequiresOriginalDirectory(t *testing.T) {
	m := testManager(t)
	for _, state := range []string{"Starting", "Running", "Stopping", "Unknown"} {
		// A reused PID (this test process) must never be treated as ownership.
		s := domain.Server{Name: state, State: state, PID: int64(os.Getpid())}
		if state == "Starting" {
			s.PID = 0
		}
		if err := m.db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		dir := m.directory(s.ID)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		f, identity, err := lockWorld(dir)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if err := m.db.Model(&s).Update("launch_directory", identity).Error; err != nil {
			t.Fatal(err)
		}
		if state == "Unknown" {
			if err := os.Rename(dir, dir+".original"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	job := domain.Job{ServerID: 1, Kind: "Start", State: "Running"}
	if err := m.db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	m.Close()
	next, err := New(m.db, filepath.Dir(m.root))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	for id := uint(1); id <= 3; id++ {
		if s := awaitServer(t, next, id, "Stopped"); s.PID != 0 {
			t.Fatal("stale PID")
		}
	}
	if j := awaitJob(t, next, job.ID); j.State != "Failed" || j.CompletedAt == nil {
		t.Fatal("interrupted job not finalized")
	}
	if !errors.Is(next.Recheck(4), ErrConflict) {
		t.Fatal("replacement directory accepted")
	}
}
