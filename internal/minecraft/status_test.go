package minecraft

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/javaruntime"
)

func TestStatusFrames(t *testing.T) {
	frame := func(json string) []byte {
		payload := binary.AppendUvarint([]byte{0}, uint64(len(json)))
		payload = append(payload, json...)
		return append(binary.AppendUvarint(nil, uint64(len(payload))), payload...)
	}
	valid := frame(`{"players":{"online":12},"description":"` + strings.Repeat("x", 300) + `"}`)
	if n := readPlayers(bytes.NewReader(valid)); n == nil || *n != 12 {
		t.Fatal("expected 12 players in multi-byte length response")
	}
	for _, invalid := range [][]byte{
		valid[:len(valid)-1], {2, 1, 0}, {2, 0, 5}, binary.AppendUvarint(nil, 1<<30),
		frame(`{`), frame(`{}`), frame(`{"players":{}}`), frame(`{"players":{"online":-1}}`),
		frame(`{"players":{"online":2147483648}}`),
	} {
		if n := readPlayers(bytes.NewReader(invalid)); n != nil {
			t.Errorf("reported %d players for invalid frame", *n)
		}
	}
}

func TestIndependentJavaServers(t *testing.T) {
	java, err := exec.LookPath("java")
	if err == nil {
		java, err = filepath.EvalSymlinks(java)
	}
	if err == nil {
		_, err = javaruntime.Validate(t.Context(), java, 25)
	}
	if err == nil {
		_, err = exec.LookPath("javac")
	}
	if err == nil {
		_, err = exec.LookPath("jar")
	}
	if err != nil {
		if os.Getenv("CHUNKD_REQUIRE_JAVA_TEST") == "1" {
			t.Fatal(err)
		}
		t.Skip("requires JDK 25")
	}
	dir := t.TempDir()
	jar := filepath.Join(dir, "server.jar")
	for _, cmd := range []*exec.Cmd{
		exec.Command("javac", "-d", dir, "testdata/StatusServer.java"),
		exec.Command("jar", "--create", "--file", jar, "--main-class", "StatusServer", "-C", dir, "StatusServer.class"),
	} {
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build status fixture: %v %s", err, out)
		}
	}
	data, err := os.ReadFile(jar)
	if err != nil {
		t.Fatal(err)
	}
	m := testManager(t)
	m.Downloads = fixtureDownloads{jar: data}
	var jobs [2]domain.Job
	var reservations [2]net.Listener
	for i, software := range []string{"vanilla", "paper"} {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		reservations[i] = l
		t.Cleanup(func() { l.Close() })
		port := int64(l.Addr().(*net.TCPAddr).Port)
		input := CreateInput{Name: software, Software: software, Version: "1.21.11", JavaPath: java, MemoryMB: 512, Port: port, EULAAccepted: true}
		jobs[i], err = m.Create(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Create(t.Context(), input); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate port %d: %v", port, err)
		}
	}
	checkJob := func(job domain.Job, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if result := awaitJob(t, m, job.ID); result.State != "Succeeded" {
			t.Fatalf("job failed: %+v", result)
		}
	}
	for i, world := range []string{"Alpha", "Beta"} {
		checkJob(jobs[i], nil)
		id := jobs[i].ServerID
		settings, err := m.Settings(id)
		if err != nil {
			t.Fatal(err)
		}
		settings.MOTD = world
		if err := m.SaveSettings(id, settings); err != nil {
			t.Fatal(err)
		}
		reservations[i].Close()
		jobs[i], err = m.Action(id, "Start")
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, job := range jobs {
		checkJob(job, nil)
	}
	a, b := jobs[0].ServerID, jobs[1].ServerID
	alpha := awaitServer(t, m, a, "Running")
	beta := awaitServer(t, m, b, "Running")
	if runtime.GOOS == "linux" {
		if lease, _, err := lockWorld(m.directory(a)); !errors.Is(err, errWorldBusy) {
			if lease != nil {
				lease.Close()
			}
			t.Fatalf("live JVM did not retain the launch lock: %v", err)
		}
	}
	if alpha.PID == beta.PID || alpha.Port == beta.Port {
		t.Fatal("servers share a process or port")
	}
	checkWorld := func(id uint, online int, want, other string) {
		t.Helper()
		d, err := m.Details(id, 0)
		if err != nil || d.Players == nil || *d.Players != online || !strings.Contains(d.Logs, want) || strings.Contains(d.Logs, other) {
			t.Fatalf("server %d: %+v, %v", id, d, err)
		}
	}
	checkWorld(a, 0, "Alpha", "Beta")
	checkWorld(b, 7, "Beta", "Alpha")
	if err := m.Command(b, "say hello"); err != nil {
		t.Fatal(err)
	}
	checkJob(m.Action(a, "Restart"))
	awaitServer(t, m, a, "Running")
	checkWorld(a, 0, "Alpha", "Beta")
	checkJob(m.Action(a, "Stop"))
	awaitServer(t, m, a, "Stopped")
	if d, err := m.Details(a, 0); err != nil || d.Players != nil {
		t.Fatal("stopped server should have no count", err)
	}
	if awaitServer(t, m, b, "Running").PID != beta.PID {
		t.Fatal("restarting Alpha replaced Beta")
	}
	checkWorld(b, 7, "Beta: say hello", "Alpha")
}
