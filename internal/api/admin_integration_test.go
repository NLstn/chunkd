//go:build linux

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/testutil"
)

// Exercise the admin's OData workflow against native fixture processes. The
// downloaded artifact and EULA flag are synthetic; no Minecraft code is used.
func TestAdminParallelLifecycleIsolation(t *testing.T) {
	java := testutil.FakeJava(t)
	t.Setenv("CHUNKD_JAVA_PATHS", java)
	a := testApp(t)
	a.minecraft.Downloads = apiDownloads{}
	cookie := login(t, a)

	jobFrom := func(w *httptest.ResponseRecorder) domain.Job {
		t.Helper()
		var job domain.Job
		if w.Code != http.StatusAccepted {
			t.Fatalf("operation: %d %s", w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil || job.ID == 0 || job.ServerID == 0 {
			t.Fatalf("job response: %+v %v", job, err)
		}
		return job
	}
	wait := func(job domain.Job) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			w := request(a, "GET", fmt.Sprintf("/odata/Jobs(%d)", job.ID), "", cookie)
			var current domain.Job
			if err := json.Unmarshal(w.Body.Bytes(), &current); err != nil || w.Code != 200 {
				t.Fatalf("job lookup: %d %s %v", w.Code, w.Body.String(), err)
			}
			if current.State == "Failed" {
				t.Fatalf("job failed: %+v", current)
			}
			if current.State == "Succeeded" && current.CompletedAt != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("job %d timeout", job.ID)
	}
	server := func(id uint) domain.Server {
		t.Helper()
		w := request(a, "GET", fmt.Sprintf("/odata/Servers(%d)", id), "", cookie)
		var s domain.Server
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != 200 {
			t.Fatalf("server lookup: %d %s %v", w.Code, w.Body.String(), err)
		}
		return s
	}
	awaitState := func(id uint, state string) domain.Server {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			s := server(id)
			if s.State == state {
				return s
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("server %d did not become %s: %+v", id, state, server(id))
		return domain.Server{}
	}
	actionPath := func(id uint, action string) string {
		return fmt.Sprintf("/odata/Servers(%d)/Chunkd.%s", id, action)
	}
	// The operation's persisted job may become terminal just before releasing
	// the per-world busy gate. Retry only the temporary conflict.
	action := func(id uint, name string) domain.Job {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		var w *httptest.ResponseRecorder
		for time.Now().Before(deadline) {
			w = request(a, "POST", actionPath(id, name), "{}", cookie)
			if w.Code != 409 {
				return jobFrom(w)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s still busy: %d %s", name, w.Code, w.Body.String())
		return domain.Job{}
	}
	provision := func(name string, port int) uint {
		t.Helper()
		body := fmt.Sprintf(`{"Name":%q,"Software":"vanilla","Version":"1.21.11","JavaPath":%q,"MemoryMB":512,"Port":%d,"EULAAccepted":true}`, name, java, port)
		job := jobFrom(request(a, "POST", "/odata/CreateServer", body, cookie))
		wait(job)
		awaitState(job.ServerID, "Stopped")
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			w := request(a, "POST", actionPath(job.ServerID, "ListWorld"), `{"Path":""}`, cookie)
			if w.Code == 200 {
				return job.ServerID
			}
			if w.Code != 409 {
				t.Fatalf("world readiness: %d %s", w.Code, w.Body.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("world remained busy after provision")
		return 0
	}
	first := provision("fixture one", 25565)
	second := provision("fixture two", 25566)
	if w := request(a, "POST", actionPath(first, "Start"), "{}", nil); w.Code != 401 {
		t.Fatalf("anonymous start: %d", w.Code)
	}
	// Concurrently request several starts of one world and one of another.
	// At most one process may launch for each world.
	type result struct {
		id uint
		w  *httptest.ResponseRecorder
	}
	gate := make(chan struct{})
	results := make(chan result, 5)
	var wg sync.WaitGroup
	for _, id := range []uint{first, first, first, first, second} {
		wg.Go(func() {
			<-gate
			results <- result{id, request(a, "POST", actionPath(id, "Start"), "{}", cookie)}
		})
	}
	close(gate)
	wg.Wait()
	close(results)
	jobs := map[uint][]domain.Job{}
	for r := range results {
		if r.w.Code == 202 {
			jobs[r.id] = append(jobs[r.id], jobFrom(r.w))
		} else if r.w.Code != 409 || r.id == second {
			t.Fatalf("parallel start of %d: %d %s", r.id, r.w.Code, r.w.Body.String())
		}
	}
	for _, id := range []uint{first, second} {
		if len(jobs[id]) != 1 {
			t.Fatalf("server %d accepted %d starts", id, len(jobs[id]))
		}
		wait(jobs[id][0])
	}
	one := awaitState(first, "Running")
	two := awaitState(second, "Running")
	if one.PID <= 0 || two.PID <= 0 || one.PID == two.PID {
		t.Fatalf("expected distinct fixture processes: %d %d", one.PID, two.PID)
	}
	if w := request(a, "POST", actionPath(first, "CreateBackup"), "{}", cookie); w.Code != 409 {
		t.Fatalf("running server backup: %d %s", w.Code, w.Body.String())
	}
	wait(action(first, "Stop"))
	awaitState(first, "Stopped")
	if s := server(second); s.State != "Running" || s.PID != two.PID {
		t.Fatalf("stopping first affected second: %+v", s)
	}

	// Inject the fixture's normal failure mode, then verify the failure
	// is visible in the admin API and does not interrupt the other world.
	mode := filepath.Join(a.cfg.DataDir, "servers", fmt.Sprint(first), "fixture-mode")
	if err := os.WriteFile(mode, []byte("crash"), 0600); err != nil {
		t.Fatal(err)
	}
	wait(action(first, "Start"))
	crashed := awaitState(first, "Crashed")
	if crashed.PID != 0 || crashed.LastError == "" {
		t.Fatalf("crash not reflected in API: %+v", crashed)
	}
	if s := server(second); s.State != "Running" || s.PID != two.PID {
		t.Fatalf("crash affected second: %+v", s)
	}
	if err := os.Remove(mode); err != nil {
		t.Fatal(err)
	}
	wait(action(first, "Start"))
	awaitState(first, "Running")
	wait(action(first, "Stop"))
	awaitState(first, "Stopped")
	wait(action(second, "Stop"))
	awaitState(second, "Stopped")

	if w := request(a, "POST", "/odata/Logout", "{}", cookie); w.Code != 204 {
		t.Fatalf("logout: %d", w.Code)
	}
	if w := request(a, "POST", actionPath(first, "Start"), "{}", cookie); w.Code != 401 {
		t.Fatalf("revoked session still controls server: %d", w.Code)
	}
}

// A world file workflow accepts relative paths within its own stopped server,
// rejects unsupported path types and never modifies Chunkd-managed files.
func TestAdminWorldFileBoundaries(t *testing.T) {
	a := testApp(t)
	cookie := login(t, a)
	s := domain.Server{Name: "Disposable fixture", State: "Stopped", Port: 25569}
	if err := a.db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(a.cfg.DataDir, "servers", fmt.Sprint(s.ID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(dir, "server.properties")
	if err := os.WriteFile(managed, []byte("server-port=25569\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(name string, body map[string]any, status int) {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := request(a, "POST", fmt.Sprintf("/odata/Servers(%d)/Chunkd.%s", s.ID, name), string(b), cookie)
		if w.Code != status {
			t.Fatalf("%s: %d != %d : %s", name, w.Code, status, w.Body.String())
		}
	}
	call("MakeWorldDir", map[string]any{"Path": "world"}, 204)
	call("MakeWorldDir", map[string]any{"Path": "world"}, 409)
	// Canonical relative directory paths must not contain parent segments.
	call("ListWorld", map[string]any{"Path": "world/.."}, 400)
	// Even an ordinary symbolic link inside this fixture is not supported.
	if err := os.Symlink("world", filepath.Join(dir, "world-link")); err != nil {
		t.Fatal(err)
	}
	call("ListWorld", map[string]any{"Path": "world-link"}, 400)
	outside := filepath.Join(t.TempDir(), "outside-marker")
	if err := os.WriteFile(outside, []byte("outside fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	// Absolute filenames are not valid world-relative paths.
	call("ReadWorld", map[string]any{"Path": outside, "Offset": 0}, 400)
	call("RemoveWorld", map[string]any{"Path": outside, "Confirm": outside}, 400)
	call("RemoveWorld", map[string]any{"Path": "server.properties", "Confirm": "server.properties"}, 400)
	if data, err := os.ReadFile(managed); err != nil || string(data) != "server-port=25569\n" {
		t.Fatalf("managed file changed: %q %v", data, err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "outside fixture" {
		t.Fatalf("outside fixture changed: %q %v", data, err)
	}
}
