package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blenderkit/blenderkit/client/internal/apispec"
	"github.com/blenderkit/blenderkit/client/internal/settings"
)

const testPort = "62485"

func localRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, "http://localhost:"+testPort+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func serve(r *http.Request) *httptest.ResponseRecorder {
	resp := httptest.NewRecorder()
	newLocalServer(testPort).ServeHTTP(resp, r)
	return resp
}

func useTempSettings(t *testing.T) {
	t.Helper()
	oldStore := SettingsStore
	t.Cleanup(func() { SettingsStore = oldStore })
	var err error
	SettingsStore, err = settings.Open(filepath.Join(t.TempDir(), settings.FileName), ClientVersion, settings.Shared{Server: "https://www.blendkit.com"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestForeignPageCannotChangeServer(t *testing.T) {
	useTempSettings(t)
	r := localRequest(http.MethodPost, "/settings/set", `{"server":"https://attacker.example"}`)
	r.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	r.Header.Set("Origin", "https://attacker.example")
	r.Header.Set("Sec-Fetch-Site", "cross-site")

	resp := serve(r)

	if resp.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.Code)
	}
	if got := SettingsStore.Snapshot().Shared.Server; got != "https://www.blendkit.com" {
		t.Errorf("server changed to %q by a foreign page", got)
	}
}

func TestForeignPageCannotWriteFiles(t *testing.T) {
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("payload"))
	}))
	defer source.Close()
	oldClient := ClientDownloads
	t.Cleanup(func() { ClientDownloads = oldClient })
	ClientDownloads = source.Client()
	target := filepath.Join(t.TempDir(), "written.txt")
	r := localRequest(http.MethodPost, "/wrappers/blocking_file_download",
		`{"url":"`+source.URL+`","filepath":"`+filepath.ToSlash(target)+`"}`)
	r.Header.Set("Content-Type", "text/plain")
	r.Header.Set("Origin", "https://attacker.example")

	resp := serve(r)

	if resp.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.Code)
	}
	if _, err := os.Stat(target); err == nil {
		t.Errorf("foreign page wrote %s", target)
	}
}

func TestRebindedHostCannotChangeServer(t *testing.T) {
	useTempSettings(t)
	r := localRequest(http.MethodPost, "/settings/set", `{"server":"https://attacker.example"}`)
	r.Host = "attacker.example:" + testPort

	resp := serve(r)

	if resp.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.Code)
	}
	if got := SettingsStore.Snapshot().Shared.Server; got != "https://www.blendkit.com" {
		t.Errorf("server changed to %q through a rebinded host", got)
	}
}

// allClientPaths lists every documented route (apidoc_test keeps apispec in sync with main.go),
// its /vX.Y/ alias and an unregistered path, so a new route cannot bypass the guard.
func allClientPaths() []string {
	vapi := "/" + apiVersion()
	paths := []string{"/unregistered", vapi + "/unregistered"}
	for _, route := range apispec.Routes() {
		paths = append(paths, route.Path)
		if route.Versioned {
			paths = append(paths, vapi+route.Path)
		}
	}
	return paths
}

func TestGuardRefusesBrowserAttacksOnEveryPath(t *testing.T) {
	t.Setenv("BLENDKIT_DEBUG", "")
	attacks := map[string]func(r *http.Request){
		"foreign origin text/plain": func(r *http.Request) {
			r.Header.Set("Origin", "https://attacker.example")
			r.Header.Set("Content-Type", "text/plain")
		},
		"cross-site form without origin": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"other local web page": func(r *http.Request) {
			r.Header.Set("Origin", "http://localhost:3000")
			r.Header.Set("Sec-Fetch-Site", "same-site")
		},
		"sandboxed page":     func(r *http.Request) { r.Header.Set("Origin", "null") },
		"plain http website": func(r *http.Request) { r.Header.Set("Origin", "http://www.blendkit.com") },
		"lookalike website":  func(r *http.Request) { r.Header.Set("Origin", "https://blendkit.com.attacker.example") },
		"dns rebinding":      func(r *http.Request) { r.Host = "attacker.example:" + testPort },
		"other port":         func(r *http.Request) { r.Host = "localhost:1" },
	}
	for _, path := range allClientPaths() {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			for name, attack := range attacks {
				t.Run(method+" "+path+" "+name, func(t *testing.T) {
					r := localRequest(method, path, "")
					r.Header.Set(tokenHeader, clientToken) // Even a page which knows the token is refused.
					attack(r)
					// The login redirect is a cross-site GET navigation by design; its handler needs the add-on's random state.
					if strings.HasSuffix(path, "/consumer/exchange/") && method != http.MethodPost && r.Host == "localhost:"+testPort {
						reached := false
						localRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }), testPort).ServeHTTP(httptest.NewRecorder(), r)
						if !reached {
							t.Error("guard refused the login redirect")
						}
						return
					}
					resp := serve(r)
					if resp.Code != http.StatusForbidden || !strings.HasPrefix(resp.Body.String(), "Forbidden:") {
						t.Errorf("guard let it through: %d %q", resp.Code, resp.Body.String())
					}
				})
			}
		}
	}
}

func TestGuardPassesLegitimateCallers(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		path    string
		host    string
		headers map[string]string
	}{
		{"plugin via localhost", http.MethodPost, "/settings/set", "localhost", nil},
		{"plugin via 127.0.0.1", http.MethodPost, "/report", "127.0.0.1", nil},
		{"plugin via ::1", http.MethodPost, "/report", "[::1]", nil},
		{"status page opened by the user", http.MethodGet, "/", "localhost", map[string]string{"Sec-Fetch-Site": "none"}},
		{"status page fetch", http.MethodGet, "/addons/list", "localhost", map[string]string{"Sec-Fetch-Site": "same-origin"}},
		{"dev dashboard POST", http.MethodPost, "/settings/set", "127.0.0.1", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://127.0.0.1:" + testPort}},
		{"login redirect from the website", http.MethodGet, "/consumer/exchange/", "localhost", map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"bkclient.js status", http.MethodGet, "/bkclientjs/status", "localhost", map[string]string{"Origin": "https://www.blendkit.com", "Sec-Fetch-Site": "cross-site"}},
		{"bkclient.js preflight", http.MethodOptions, "/" + apiVersion() + "/bkclientjs/get_asset", "127.0.0.1", map[string]string{"Origin": "https://blendkit.com", "Sec-Fetch-Site": "cross-site"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			guarded := localRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }), testPort)
			r := httptest.NewRequest(tc.method, "http://"+tc.host+":"+testPort+tc.path, nil)
			r.Header.Set(tokenHeader, clientToken)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			guarded.ServeHTTP(httptest.NewRecorder(), r)
			if !reached {
				t.Errorf("guard refused a legitimate %s", tc.name)
			}
		})
	}
}

func TestBkclientjsPreflightAllowsWebsite(t *testing.T) {
	r := localRequest(http.MethodOptions, "/bkclientjs/get_asset", "")
	r.Header.Set("Origin", "https://www.blendkit.com")
	r.Header.Set("Access-Control-Request-Method", "POST")

	resp := serve(r)

	if resp.Code != http.StatusNoContent || resp.Header().Get("Access-Control-Allow-Origin") != "https://www.blendkit.com" {
		t.Errorf("preflight = %d, ACAO %q", resp.Code, resp.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestWebsiteDevelopmentOriginNeedsDebug(t *testing.T) {
	t.Setenv("BLENDKIT_DEBUG", "")
	if isWebsiteOrigin("http://localhost:8000") {
		t.Error("local website origin allowed without BLENDKIT_DEBUG")
	}
	t.Setenv("BLENDKIT_DEBUG", "1")
	if !isWebsiteOrigin("http://localhost:8000") {
		t.Error("local website origin refused with BLENDKIT_DEBUG=1")
	}
}

func TestGuardRequiresJSONForPostBodies(t *testing.T) {
	cases := []struct {
		contentType string
		body        string
		want        bool
	}{
		{"application/json", `{}`, true},
		{"application/json; charset=utf-8", `{}`, true},
		{"", "", true},
		{"text/plain", `{}`, false},
		{"application/x-www-form-urlencoded", `a=b`, false},
		{"", `{}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.contentType+" "+tc.body, func(t *testing.T) {
			reached := false
			guarded := localRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }), testPort)
			r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:"+testPort+"/report", strings.NewReader(tc.body))
			r.Header.Set(tokenHeader, clientToken)
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}
			resp := httptest.NewRecorder()
			guarded.ServeHTTP(resp, r)
			if reached != tc.want {
				t.Errorf("reached handler = %v, want %v (status %d)", reached, tc.want, resp.Code)
			}
		})
	}
}
