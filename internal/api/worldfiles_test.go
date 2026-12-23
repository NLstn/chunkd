//go:build linux

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/minecraft"
)

func TestWorldFilesAndBackupAdminWorkflow(t *testing.T) {
	a := testApp(t)
	cookie := login(t, a)
	server := domain.Server{Name: "Disposable world", State: "Stopped", Port: 25569}
	if err := a.db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(a.cfg.DataDir, "servers", fmt.Sprint(server.ID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server.jar", "eula.txt", "server.properties"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture, not a game"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(name string, params map[string]any, status int) []byte {
		t.Helper()
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		w := request(a, "POST", fmt.Sprintf("/odata/Servers(%d)/Chunkd.%s", server.ID, name), string(b), cookie)
		if w.Code != status {
			t.Fatalf("%s: %d != %d : %s", name, w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}
	if w := request(a, "POST", fmt.Sprintf("/odata/Servers(%d)/Chunkd.ListWorld", server.ID), `{"Path":""}`, nil); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	call("MakeWorldDir", map[string]any{"Path": "world"}, 204)
	fixture := bytes.Repeat([]byte("disposable"), 30000)
	token := "12345678-1234-1234-1234-123456789012"
	upload := func(data []byte, replace bool) {
		expected := ""
		if replace {
			info, err := os.Stat(filepath.Join(dir, "world", "test.txt"))
			if err != nil {
				t.Fatal(err)
			}
			expected = info.ModTime().UTC().Format(time.RFC3339Nano)
		}
		for offset := 0; offset < len(data); {
			end := min(len(data), offset+256*1024)
			call("UploadWorld", map[string]any{"Path": "world/test.txt", "Data": base64.StdEncoding.EncodeToString(data[offset:end]), "Token": token, "Offset": offset, "Total": len(data), "Replace": replace, "ExpectedModified": expected}, 204)
			offset = end
		}
	}
	upload(fixture, false)
	if actual, err := os.ReadFile(filepath.Join(dir, "world", "test.txt")); err != nil || !bytes.Equal(actual, fixture) {
		t.Fatalf("upload mismatch: %v", err)
	}
	call("RenameWorld", map[string]any{"Path": "world/test.txt", "NewPath": "world/renamed.txt"}, 204)
	call("RenameWorld", map[string]any{"Path": "world/renamed.txt", "NewPath": "world/test.txt"}, 204)
	if err := os.WriteFile(filepath.Join(dir, "world", "disposable.txt"), []byte("fixture to remove"), 0600); err != nil {
		t.Fatal(err)
	}
	call("RemoveWorld", map[string]any{"Path": "world/disposable.txt", "Confirm": "wrong"}, 400)
	call("RemoveWorld", map[string]any{"Path": "world/disposable.txt", "Confirm": "world/disposable.txt"}, 204)
	if _, err := os.Stat(filepath.Join(dir, "world", "disposable.txt")); !os.IsNotExist(err) {
		t.Fatal("file not removed")
	}
	var listed struct {
		Value []struct {
			Name      string
			Directory bool
		}
	}
	if err := json.Unmarshal(call("ListWorld", map[string]any{"Path": "world"}, 200), &listed); err != nil || len(listed.Value) != 1 || listed.Value[0].Name != "test.txt" {
		t.Fatalf("listing: %+v %v", listed, err)
	}
	var read struct {
		Value struct {
			Data  string
			Total int64
		}
	}
	if err := json.Unmarshal(call("ReadWorld", map[string]any{"Path": "world/test.txt", "Offset": 0}, 200), &read); err != nil {
		t.Fatal(err)
	}
	if data, err := base64.StdEncoding.DecodeString(read.Value.Data); err != nil || !bytes.Equal(data, fixture[:256*1024]) || read.Value.Total != int64(len(fixture)) {
		t.Fatal("download mismatch")
	}
	wait := func(body []byte) {
		t.Helper()
		var j domain.Job
		if err := json.Unmarshal(body, &j); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			w := request(a, "GET", fmt.Sprintf("/odata/Jobs(%d)", j.ID), "", cookie)
			if w.Code != http.StatusOK {
				t.Fatalf("job read: %s", w.Body.String())
			}
			if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
				t.Fatal(err)
			}
			if j.State == "Succeeded" {
				return
			}
			if j.State == "Failed" {
				t.Fatalf("job: %+v", j)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("job timeout")
	}
	wait(call("CreateBackup", map[string]any{}, 202))
	var archives struct {
		Value []struct {
			Name string
			Size int64
		}
	}
	if err := json.Unmarshal(call("ListBackups", map[string]any{}, 200), &archives); err != nil || len(archives.Value) != 1 || archives.Value[0].Size == 0 {
		t.Fatalf("backups: %+v %v", archives, err)
	}
	var settings struct{ Value minecraft.BackupSettings }
	if err := json.Unmarshal(call("BackupSettings", map[string]any{}, 200), &settings); err != nil || settings.Value.UsedBytes != archives.Value[0].Size {
		t.Fatalf("backup settings: %+v %v", settings, err)
	}
	call("SetBackupQuota", map[string]any{"Bytes": archives.Value[0].Size * 2}, 204)
	name := archives.Value[0].Name
	call("ReadBackup", map[string]any{"Name": name, "Offset": 0}, 200)
	// Restart the application against its existing persisted state.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	h, err := New(a.db, a.cfg)
	if err != nil {
		t.Fatal(err)
	}
	a = h.(*app)
	defer a.Close()
	if err := json.Unmarshal(call("BackupSettings", map[string]any{}, 200), &settings); err != nil || settings.Value.QuotaBytes != archives.Value[0].Size*2 {
		t.Fatalf("persisted quota: %+v %v", settings, err)
	}
	call("ReadBackup", map[string]any{"Name": name, "Offset": 0}, 200)
	upload([]byte("new file content"), true)
	call("RestoreBackup", map[string]any{"Name": name, "Confirm": "wrong"}, 400)
	wait(call("RestoreBackup", map[string]any{"Name": name, "Confirm": name}, 202))
	if actual, err := os.ReadFile(filepath.Join(dir, "world", "test.txt")); err != nil || !bytes.Equal(actual, fixture) {
		t.Fatalf("restored file mismatch: %v", err)
	}
	if actual, err := os.ReadFile(filepath.Join(dir, "server.properties")); err != nil || string(actual) != "fixture, not a game" {
		t.Fatal("managed properties changed")
	}
	retained, _ := filepath.Glob(filepath.Join(a.cfg.DataDir, "servers", ".restore-*"))
	if len(retained) != 1 {
		t.Fatalf("prior tree not retained: %v", retained)
	}
	if actual, err := os.ReadFile(filepath.Join(retained[0], "world", "test.txt")); err != nil || string(actual) != "new file content" {
		t.Fatal("prior world lost")
	}
	// A damaged backup cannot displace the current tree.
	broken := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.zip"
	if err := os.WriteFile(filepath.Join(a.cfg.DataDir, "servers", ".backups", fmt.Sprint(server.ID), broken), []byte("ordinary invalid zip fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	var j domain.Job
	if err := json.Unmarshal(call("RestoreBackup", map[string]any{"Name": broken, "Confirm": broken}, 202), &j); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		w := request(a, "GET", fmt.Sprintf("/odata/Jobs(%d)", j.ID), "", cookie)
		if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
			t.Fatal(err)
		}
		if j.State == "Failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if j.State != "Failed" {
		t.Fatalf("invalid backup unexpectedly succeeded: %+v", j)
	}
	if actual, err := os.ReadFile(filepath.Join(dir, "world", "test.txt")); err != nil || !bytes.Equal(actual, fixture) {
		t.Fatal("failed restore displaced world")
	}
	if err := a.db.Model(&server).Update("state", "Running").Error; err != nil {
		t.Fatal(err)
	}
	call("ListWorld", map[string]any{"Path": "world"}, 409)
	call("CreateBackup", map[string]any{}, 409)
	if err := a.db.Model(&server).Update("state", "Stopped").Error; err != nil {
		t.Fatal(err)
	}
	// Integrate with server admin removal: backups remain outside its archived world.
	call("RemoveServer", map[string]any{"Confirmation": server.Name}, 204)
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "servers", ".backups", fmt.Sprint(server.ID), name)); err != nil {
		t.Fatalf("backup lost after unregistering: %v", err)
	}
	if _, err := os.Stat(filepath.Join(a.cfg.DataDir, "servers", fmt.Sprintf(".removed-%d", server.ID), "world", "test.txt")); err != nil {
		t.Fatalf("world not archived: %v", err)
	}
}
