package api

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/testutil"
)

func TestAdminHostConfigAndRemoval(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("directory ownership is Linux-only")
	}
	java := testutil.FakeJava(t)
	t.Setenv("CHUNKD_JAVA_PATHS", java)
	a := testApp(t)
	cookie := login(t, a)
	s := domain.Server{Name: "World", State: "Stopped", Port: 25565, MemoryMB: 512, RequiredJava: 21, JavaPath: java}
	other := domain.Server{Name: "Other", State: "Running", Port: 25566, PID: 42}
	failed := domain.Server{Name: "Failed", State: "Failed", Port: 25567, RequiredJava: 21, JavaPath: java}
	for _, v := range []*domain.Server{&s, &other, &failed} {
		if err := a.db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(a.cfg.DataDir, "servers", fmt.Sprint(s.ID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "world.dat"), []byte("fixture world"), 0600); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/odata/Servers(%d)/Chunkd.UpdateHostConfig", s.ID)
	body := fmt.Sprintf(`{"Name":"New name","JavaPath":%q,"MemoryMB":1024,"Port":25566}`, java)
	if w := request(a, "POST", path, body, nil); w.Code != 401 {
		t.Fatalf("anonymous %d", w.Code)
	}
	if w := request(a, "POST", path, body, cookie); w.Code != 409 {
		t.Fatalf("duplicate port %d %s", w.Code, w.Body.String())
	}
	body = strings.Replace(body, "25566", "25568", 1)
	if w := request(a, "POST", path, body, cookie); w.Code != 204 {
		t.Fatalf("update %d %s", w.Code, w.Body.String())
	}
	if w := request(a, "GET", fmt.Sprintf("/odata/Servers(%d)", s.ID), "", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "New name") {
		t.Fatalf("stored configuration %d %s", w.Code, w.Body.String())
	}
	remove := func(id uint, name string, expected int) {
		t.Helper()
		w := request(a, "POST", fmt.Sprintf("/odata/Servers(%d)/Chunkd.RemoveServer", id), fmt.Sprintf(`{"Confirmation":%q}`, name), cookie)
		if w.Code != expected {
			t.Fatalf("remove %d: %d %s", id, w.Code, w.Body.String())
		}
	}
	remove(s.ID, "World", 400)
	remove(other.ID, "Other", 409)
	remove(s.ID, "New name", 204)
	archive := filepath.Join(a.cfg.DataDir, "servers", fmt.Sprintf(".removed-%d", s.ID), "world.dat")
	if b, err := os.ReadFile(archive); err != nil || string(b) != "fixture world" {
		t.Fatalf("archive not retained: %q %v", b, err)
	}
	if w := request(a, "GET", fmt.Sprintf("/odata/Servers(%d)", s.ID), "", cookie); w.Code != 404 {
		t.Fatalf("removed row: %d", w.Code)
	}
	remove(failed.ID, "Failed", 204)
}
