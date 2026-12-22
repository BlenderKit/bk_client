package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func setServer(t *testing.T, server string) {
	t.Helper()
	oldServer, oldStore := Server, SettingsStore
	t.Cleanup(func() { Server, SettingsStore = oldServer, oldStore })
	Server, SettingsStore = &server, nil
}

func TestIsAllowedServer(t *testing.T) {
	setServer(t, "http://192.168.1.5:8001/")
	for server, want := range map[string]bool{
		"https://www.blendkit.com":             true,
		"https://devel.blendkit.com":           true,
		"https://www.blenderkit.com":           true,
		"http://localhost:8001":                true,
		"http://192.168.1.5:8001":              true,
		"http://192.168.1.6:8001":              false,
		"http://www.blendkit.com":              false,
		"https://example.com":                  false,
		"https://blendkit.com.example.com":     false,
		"https://notblendkit.com":              false,
		"https://example.com/www.blendkit.com": false,
		"https://www.blendkit.com@example.com": false,
	} {
		if got := isAllowedServer(server); got != want {
			t.Errorf("isAllowedServer(%q) = %v, want %v", server, got, want)
		}
	}
}

func TestCheckServiceURL(t *testing.T) {
	setServer(t, "http://localhost:8001")
	for url, want := range map[string]bool{
		"https://www.blendkit.com/api/v1/search/": true,
		"https://public.blenderkit.com/a.jpg":     true,
		"http://localhost:8001/api/v1/":           true,
		"http://localhost:8002/":                  false,
		"https://example.com/":                    false,
		"file:///etc/passwd":                      false,
		"/relative":                               false,
	} {
		if err := checkServiceURL(url); (err == nil) != want {
			t.Errorf("checkServiceURL(%q) = %v, want allowed %v", url, err, want)
		}
	}
}

func TestServiceTransport(t *testing.T) {
	received := ""
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		received = r.Header.Get("Authorization")
	}))
	defer server.Close()
	client := http.Client{Transport: serviceTransport{http.DefaultTransport}}
	for current, want := range map[string]string{server.URL: "Bearer key", "https://www.blendkit.com": ""} {
		setServer(t, current)
		req, _ := http.NewRequest("GET", server.URL, nil)
		req.Header.Set("Authorization", "Bearer key")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if received != want {
			t.Errorf("server %s: Authorization = %q, want %q", current, received, want)
		}
	}
}

func TestCheckBlenderExecutable(t *testing.T) {
	dir := t.TempDir()
	for path, want := range map[string]bool{
		filepath.Join(dir, "blender.exe"):         true,
		filepath.Join(dir, "Blender"):             true,
		filepath.Join(dir, "org.blender.Blender"): true,
		filepath.Join(dir, "bforartists"):         true,
		filepath.Join(dir, "blender", "cmd.exe"):  false,
		"blender":                                 false,
		"":                                        false,
	} {
		if err := checkBlenderExecutable(path); (err == nil) != want {
			t.Errorf("checkBlenderExecutable(%q) = %v, want allowed %v", path, err, want)
		}
	}
}

func TestIsBundledScript(t *testing.T) {
	for id, want := range map[string]bool{
		"export_glb": true, "export_usd": true, "rhino_material": true,
		"": false, "unknown": false, "../tools/export_glb": false, `..\tools\export_glb`: false, "/export_glb": false,
	} {
		if got := isBundledScript(id); got != want {
			t.Errorf("isBundledScript(%q) = %v, want %v", id, got, want)
		}
	}
}
