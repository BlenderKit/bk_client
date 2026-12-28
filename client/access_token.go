/*##### BEGIN GPL LICENSE BLOCK #####

  This program is free software; you can redistribute it and/or
  modify it under the terms of the GNU General Public License
  as published by the Free Software Foundation; either version 2
  of the License, or (at your option) any later version.

  This program is distributed in the hope that it will be useful,
  but WITHOUT ANY WARRANTY; without even the implied warranty of
  MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
  GNU General Public License for more details.

  You should have received a copy of the GNU General Public License
  along with this program; if not, write to the Free Software Foundation,
  Inc., 51 Franklin Street, Fifth Floor, Boston, MA 02110-1301, USA.

##### END GPL LICENSE BLOCK #####*/

package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// tokenHeader carries the Client token in requests to the local API.
const tokenHeader = "Blendkit-Client-Token"

// clientToken is generated at each start. Local programs of the same user read it
// from the token file, see tokenFilePaths.
var clientToken = randomHex()

func randomHex() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("no source of randomness: %v", err))
	}
	return hex.EncodeToString(b)
}

// tokenFilePaths returns where the token of a Client on the port is stored, in the
// order in which add-ons look for it:
//  1. <client directory>/tokens/<port>, see clientDirectoryPath
//  2. <user's temporary directory>/blendkit_client/tokens/<port>, used when the
//     client directory is not writable. The directory is %TEMP% on Windows, $TMPDIR
//     on macOS and $XDG_RUNTIME_DIR elsewhere, which belong to a single user.
func tokenFilePaths(port string) []string {
	var paths []string
	if dir := clientDirectoryPath(); dir != "" {
		paths = append(paths, filepath.Join(dir, "tokens", port))
	}
	variable := "XDG_RUNTIME_DIR"
	switch runtime.GOOS {
	case "windows":
		variable = "TEMP"
	case "darwin":
		variable = "TMPDIR"
	}
	if dir := os.Getenv(variable); dir != "" {
		path := filepath.Join(dir, "blendkit_client", "tokens", port)
		if !contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

// storeToken writes the token file, readable only by the user. Call it once the
// port is bound, so that the file of another running Client is not overwritten.
func storeToken(port, token string) error {
	var errs []error
	stored := false
	for _, path := range tokenFilePaths(port) {
		if stored {
			os.Remove(path) // Left there by an older Client.
			continue
		}
		if err := writePrivateFile(path, token); err != nil {
			errs = append(errs, err)
			os.Remove(path) // An outdated token would be found first.
			continue
		}
		stored = true
	}
	if !stored {
		return fmt.Errorf("no place to store the Client token: %w", errors.Join(errs...))
	}
	return nil
}

func writePrivateFile(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".new-*") // Created with 0600 permissions.
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		os.Remove(file.Name())
	}
	return err
}

// Headers of the /hello handshake, see helloHandler.
const (
	challengeHeader    = "Blendkit-Client-Challenge"
	proofHeader        = "Blendkit-Client-Proof"
	maxChallengeLength = 128
)

// clientProof is the answer to a challenge. It contains the port, so that it is not
// valid for a Client on another one.
func clientProof(token, challenge, port string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(challenge + ":" + port))
	return hex.EncodeToString(mac.Sum(nil))
}

// helloHandler lets local programs check that they talk to the Client which stored the
// token file. They call it before other requests on the same connection, and send the
// token only after the proof matches.
func helloHandler(w http.ResponseWriter, r *http.Request) {
	challenge := r.Header.Get(challengeHeader)
	if challenge == "" || len(challenge) > maxChallengeLength {
		http.Error(w, "Missing or too long "+challengeHeader, http.StatusBadRequest)
		return
	}
	w.Header().Set(proofHeader, clientProof(clientToken, challenge, *Port))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// pageCodes are one-time codes with which the tray opens the Client's own pages.
// The page exchanges the code for the token, so the token is never in a URL.
var pageCodes = struct {
	sync.Mutex
	expiry map[string]time.Time
}{expiry: map[string]time.Time{}}

const pageCodeLifetime = time.Minute

func newPageCode() string {
	code := randomHex()
	pageCodes.Lock()
	defer pageCodes.Unlock()
	pageCodes.expiry[code] = time.Now().Add(pageCodeLifetime)
	return code
}

func redeemPageCode(code string) bool {
	pageCodes.Lock()
	defer pageCodes.Unlock()
	expiry, ok := pageCodes.expiry[code]
	delete(pageCodes.expiry, code)
	return ok && time.Now().Before(expiry)
}

// PageUnlockData is the body of a /page/unlock request.
type PageUnlockData struct {
	Code string `json:"code"`
}

func pageUnlockHandler(w http.ResponseWriter, r *http.Request) {
	var data PageUnlockData
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		http.Error(w, "Error parsing JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !redeemPageCode(data.Code) {
		http.Error(w, "Unknown or expired code", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]string{"token": clientToken})
}
