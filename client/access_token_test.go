package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStoreToken(t *testing.T) {
	home, temp := t.TempDir(), t.TempDir()
	for _, name := range []string{"LOCALAPPDATA", "XDG_DATA_HOME"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"TEMP", "TMPDIR", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, temp)
	}
	main := filepath.Join(home, "blendkit_client", "tokens", "1234")
	fallback := filepath.Join(temp, "blendkit_client", "tokens", "1234")
	check := func(path, want string) {
		t.Helper()
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}

	for _, token := range []string{"first", "second"} {
		if err := storeToken("1234", token); err != nil {
			t.Fatal(err)
		}
		check(main, token)
	}
	check(fallback, "")
	if info, err := os.Stat(main); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("permissions = %v, want 0600", info.Mode().Perm())
	}

	// The client directory is not writable.
	if err := os.RemoveAll(filepath.Join(home, "blendkit_client")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "blendkit_client"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := storeToken("1234", "third"); err != nil {
		t.Fatal(err)
	}
	check(fallback, "third")

	// Both directories are the same.
	for _, name := range []string{"LOCALAPPDATA", "XDG_DATA_HOME"} {
		t.Setenv(name, temp)
	}
	if err := storeToken("1234", "fourth"); err != nil {
		t.Fatal(err)
	}
	check(fallback, "fourth")
}

func TestPageCodes(t *testing.T) {
	code := newPageCode()
	if !redeemPageCode(code) {
		t.Error("new code was refused")
	}
	if redeemPageCode(code) {
		t.Error("code was accepted twice")
	}
	if redeemPageCode("") {
		t.Error("empty code was accepted")
	}
	expired := newPageCode()
	pageCodes.Lock()
	pageCodes.expiry[expired] = time.Now().Add(-time.Second)
	pageCodes.Unlock()
	if redeemPageCode(expired) {
		t.Error("expired code was accepted")
	}
}

func TestHelloProof(t *testing.T) {
	setClientVersion(t, "1.14.0")
	port := "62485"
	oldPort := Port
	Port = &port
	t.Cleanup(func() { Port = oldPort })
	handler := newLocalServer(port)
	hello := func(challenge string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/hello", nil)
		req.Host = "127.0.0.1:" + port
		if challenge != "" {
			req.Header.Set(challengeHeader, challenge)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	rr := hello("abc")
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rr.Code)
	}
	if got, want := rr.Header().Get(proofHeader), clientProof(clientToken, "abc", port); got != want {
		t.Errorf("proof = %q, want %q", got, want)
	}
	for name, other := range map[string]string{
		"challenge": clientProof(clientToken, "abd", port),
		"port":      clientProof(clientToken, "abc", "65425"),
		"token":     clientProof("other", "abc", port),
	} {
		if rr.Header().Get(proofHeader) == other {
			t.Errorf("the proof does not depend on the %s", name)
		}
	}
	for _, challenge := range []string{"", strings.Repeat("a", maxChallengeLength+1)} {
		if rr := hello(challenge); rr.Code != http.StatusBadRequest || rr.Header().Get(proofHeader) != "" {
			t.Errorf("challenge of %d characters: status = %d, proof = %q", len(challenge), rr.Code, rr.Header().Get(proofHeader))
		}
	}
}

// The add-on tests expect the same value, so that both sides compute the same proof.
func TestClientProofValue(t *testing.T) {
	const want = "2e0d42de8a877c125745f4fb5188f12a59185d3e84c60d7742cfbcc753b9eb14"
	if got := clientProof("token", "challenge", "62485"); got != want {
		t.Errorf("proof = %q, want %q", got, want)
	}
}
