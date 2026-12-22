package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blenderkit/blenderkit/client/internal/settings"
)

func TestSettingsServerChangeRoutesFutureRequests(t *testing.T) {
	requests := make(chan string, 2)
	original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- "original"
		w.WriteHeader(http.StatusOK)
	}))
	defer original.Close()
	changed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- "changed"
		w.WriteHeader(http.StatusOK)
	}))
	defer changed.Close()
	oldServer, oldStore, oldClient := Server, SettingsStore, ClientAPI
	t.Cleanup(func() { Server, SettingsStore, ClientAPI = oldServer, oldStore, oldClient })
	Server = &original.URL
	ClientAPI = changed.Client()
	var err error
	SettingsStore, err = settings.Open(filepath.Join(t.TempDir(), settings.FileName), ClientVersion, settings.Shared{Server: original.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp := httptest.NewRecorder()
	changedURL := changed.URL + "/"
	body, err := json.Marshal(SetSettingsData{Server: &changedURL})
	if err != nil {
		t.Fatal(err)
	}
	setSettingsHandler(resp, httptest.NewRequest(http.MethodPost, "/settings/set", strings.NewReader(string(body))))
	if resp.Code != http.StatusOK {
		t.Fatalf("settings update failed: %s", resp.Body.String())
	}
	if got := SettingsStore.Snapshot().Shared.Server; got != changed.URL {
		t.Fatalf("normalized server = %q, want %q", got, changed.URL)
	}
	forwardEvent(ReportEventData{Event: "server_change_test"})
	if got := <-requests; got != "changed" {
		t.Fatalf("after server settings change, request reached %s server", got)
	}
}

func TestSettingsServerRejectsInvalidURLs(t *testing.T) {
	oldStore := SettingsStore
	t.Cleanup(func() { SettingsStore = oldStore })
	var err error
	SettingsStore, err = settings.Open(filepath.Join(t.TempDir(), settings.FileName), ClientVersion, settings.Shared{Server: "https://original.test"})
	if err != nil {
		t.Fatal(err)
	}
	before := SettingsStore.Snapshot().Revision
	for _, server := range []string{"", "file:///tmp/server", "https://", "https://user:password@example.test", "https://example.test?query=x",
		"https://attacker.example", "http://www.blendkit.com", "https://blendkit.com.attacker.example", "http://192.168.1.10:8000"} {
		t.Run(server, func(t *testing.T) {
			body, err := json.Marshal(SetSettingsData{Server: &server})
			if err != nil {
				t.Fatal(err)
			}
			resp := httptest.NewRecorder()
			setSettingsHandler(resp, httptest.NewRequest(http.MethodPost, "/settings/set", strings.NewReader(string(body))))
			if resp.Code != http.StatusBadRequest {
				t.Fatalf("invalid server returned %d: %s", resp.Code, resp.Body.String())
			}
			if snap := SettingsStore.Snapshot(); snap.Shared.Server != "https://original.test" || snap.Revision != before {
				t.Fatal("invalid server changed settings")
			}
		})
	}
}

func TestSettingsEditorSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), settings.FileName)
	store, err := settings.Open(path, ClientVersion, settings.Shared{Server: "https://original.test"})
	if err != nil {
		t.Fatal(err)
	}
	old := SettingsStore
	SettingsStore = store
	t.Cleanup(func() { SettingsStore = old })

	blenderPath := filepath.Join(t.TempDir(), "blender.exe") // Absolute on every platform.
	blenderPathJSON, err := json.Marshal(blenderPath)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		handler http.HandlerFunc
		body    string
	}{
		{setSettingsHandler, `{"usage_data_opt_out":true}`},
		{setVariableHandler, `{"plugin":"offline-app","variable":"options","value":"{\"count\":3,\"enabled\":true}"}`},
		{setVariableHandler, `{"variable":"text","value":"00123"}`},
		{setExecutableHandler, `{"name":"blender","version":"4.2","path":` + string(blenderPathJSON) + `,"args":["--background","file with spaces.blend"]}`},
	}
	for _, tt := range tests {
		resp := httptest.NewRecorder()
		tt.handler(resp, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)))
		if resp.Code != http.StatusOK {
			t.Fatalf("save status = %d: %s", resp.Code, resp.Body.String())
		}
	}
	reopened, err := settings.Open(path, ClientVersion, settings.Shared{})
	if err != nil {
		t.Fatal(err)
	}
	snap := reopened.Snapshot()
	if !snap.Shared.UsageDataOptOut || snap.Shared.Server != "https://original.test" {
		t.Fatalf("shared patch changed unrelated fields: %+v", snap.Shared)
	}
	if snap.PluginVariables["offline-app"]["options"] != `{"count":3,"enabled":true}` ||
		snap.GlobalVariables["text"] != "00123" {
		t.Fatal("variable strings were not preserved")
	}
	exe := snap.Executables["blender"][0]
	if exe.Path != blenderPath || len(exe.Args) != 2 || exe.Args[1] != "file with spaces.blend" {
		t.Fatalf("unexpected executable: %+v", exe)
	}
	resp := httptest.NewRecorder()
	getSettingsHandler(resp, httptest.NewRequest(http.MethodGet, "/settings/get", nil))
	var loaded settings.Snapshot
	if err := json.Unmarshal(resp.Body.Bytes(), &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.PluginVariables["offline-app"]["options"] != snap.PluginVariables["offline-app"]["options"] {
		t.Fatal("saved offline app settings missing from editor snapshot")
	}
}

func TestSettingsEditorReportsPersistenceErrors(t *testing.T) {
	// Opening a directory as the destination file makes replacement fail on all
	// platforms, without depending on permission semantics.
	path := filepath.Join(t.TempDir(), settings.FileName)
	store, err := settings.Open(path, ClientVersion, settings.Shared{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	old := SettingsStore
	SettingsStore = store
	t.Cleanup(func() { SettingsStore = old })

	tests := []struct {
		name    string
		handler http.HandlerFunc
		body    string
	}{
		{"shared", setSettingsHandler, `{"usage_data_opt_out":true}`},
		{"variable", setVariableHandler, `{"plugin":"offline","variable":"x","value":"false"}`},
		{"executable", setExecutableHandler, `{"name":"other","path":"new-path"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := httptest.NewRecorder()
			tt.handler(resp, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)))
			if resp.Code != http.StatusInternalServerError || !strings.Contains(resp.Body.String(), "not saved") {
				t.Fatalf("persistence failure returned %d: %s", resp.Code, resp.Body.String())
			}
		})
	}
}

func TestSettingsServerAcceptsBlendkitAndLocalServers(t *testing.T) {
	oldStore := SettingsStore
	t.Cleanup(func() { SettingsStore = oldStore })
	var err error
	SettingsStore, err = settings.Open(filepath.Join(t.TempDir(), settings.FileName), ClientVersion, settings.Shared{Server: "https://www.blendkit.com"})
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range []string{"https://www.blendkit.com", "https://devel.blendkit.com", "https://blendkit.com", "https://www.blenderkit.com", "http://localhost:8001", "http://127.0.0.1:8001", "https://[::1]:8443"} {
		t.Run(server, func(t *testing.T) {
			body, err := json.Marshal(SetSettingsData{Server: &server})
			if err != nil {
				t.Fatal(err)
			}
			resp := httptest.NewRecorder()
			setSettingsHandler(resp, httptest.NewRequest(http.MethodPost, "/settings/set", strings.NewReader(string(body))))
			if resp.Code != http.StatusOK || SettingsStore.Snapshot().Shared.Server != server {
				t.Fatalf("server %s refused: %d %s", server, resp.Code, resp.Body.String())
			}
		})
	}
}

func TestDisallowedStoredServerIsResetAtStartup(t *testing.T) {
	dir := t.TempDir()
	_, err := settings.Open(filepath.Join(dir, settings.FileName), "1.13.0", settings.Shared{Server: "https://attacker.example"})
	if err != nil {
		t.Fatal(err)
	}
	store, err := settings.Open(filepath.Join(dir, settings.FileName), ClientVersion, settings.Shared{Server: "https://www.blendkit.com"})
	if err != nil {
		t.Fatal(err)
	}

	if err := resetDisallowedServer(store, "https://www.blendkit.com"); err != nil {
		t.Fatal(err)
	}

	if got := store.Snapshot().Shared.Server; got != "https://www.blendkit.com" {
		t.Fatalf("server = %q, want the startup server", got)
	}
}
