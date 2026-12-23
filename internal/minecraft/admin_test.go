package minecraft

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/testutil"
)

func TestHostPortMaterializedAndRemovalRecovered(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux directory locks")
	}
	m := testManager(t)
	java := testutil.FakeJava(t)
	t.Setenv("CHUNKD_JAVA_PATHS", java)
	j, err := m.Create(context.Background(), CreateInput{Name: "World", Software: "vanilla", Version: "1.21.11", JavaPath: java, MemoryMB: 512, Port: 25565, EULAAccepted: true})
	if err != nil {
		t.Fatal(err)
	}
	if job := awaitJob(t, m, j.ID); job.State != "Succeeded" {
		t.Fatal(job)
	}
	if err = m.UpdateHostConfig(context.Background(), j.ServerID, HostConfig{Name: "Updated", JavaPath: java, MemoryMB: 1024, Port: 25570}); err != nil {
		t.Fatal(err)
	}
	started, err := m.Action(j.ServerID, "Start")
	if err != nil {
		t.Fatal(err)
	}
	if job := awaitJob(t, m, started.ID); job.State != "Succeeded" {
		t.Fatal(job)
	}
	awaitServer(t, m, j.ServerID, "Running")
	properties, err := os.ReadFile(filepath.Join(m.directory(j.ServerID), "server.properties"))
	if err != nil || !strings.Contains(string(properties), "server-port=25570\n") || strings.Contains(string(properties), "server-port=25565") {
		t.Fatalf("port was not materialized: %s %v", properties, err)
	}
	if err = m.RemoveServer(j.ServerID, "Updated"); err == nil {
		t.Fatal("running server removed")
	}
	stopped, err := m.Action(j.ServerID, "Stop")
	if err != nil {
		t.Fatal(err)
	}
	if job := awaitJob(t, m, stopped.ID); job.State != "Succeeded" {
		t.Fatal(job)
	}
	awaitServer(t, m, j.ServerID, "Stopped")
	// Simulate process stopping between archive rename and DB delete.
	archived := filepath.Join(m.root, removedName(j.ServerID))
	if err = os.Rename(m.directory(j.ServerID), archived); err != nil {
		t.Fatal(err)
	}
	if err = m.recoverRemovals(m.db); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(m.directory(j.ServerID), "server.jar")); err != nil {
		t.Fatal(err)
	}
	if err = m.RemoveServer(j.ServerID, "Updated"); err != nil {
		t.Fatal(err)
	}
	if err = m.recoverRemovals(m.db); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(archived, "server.jar")); err != nil {
		t.Fatal("archive lost", err)
	}
	var count int64
	m.db.Model(&domain.Server{}).Where("port = ?", 25570).Count(&count)
	if count != 0 {
		t.Fatal("port not freed")
	}
}

func TestRewriteAssignedPort(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"preserves format", "# comment\\\r\n\r\n  server-port : 25565\r\nmotd=Mine\r\n", "# comment\\\r\n\r\n  server-port : 25570\r\nmotd=Mine\r\n"},
		{"whitespace separator", "server-port 25565\n", "server-port 25570\n"},
		{"missing", "# note\nmotd=world", "# note\nmotd=world\nserver-port=25570\n"},
		{"duplicate", "server-port=1\nserver-port:2", "server-port=25570\nserver-port:25570"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := rewriteAssignedPort([]byte(tc.in), 25570)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, err %v; want %q", got, err, tc.want)
			}
		})
	}
}
