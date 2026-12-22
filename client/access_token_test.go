package main

import (
	"os"
	"path/filepath"
	"runtime"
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
