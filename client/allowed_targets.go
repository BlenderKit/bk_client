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
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/blenderkit/blenderkit/client/internal/settings"
)

func isBlendkitHost(host string) bool {
	host = strings.ToLower(host)
	for _, domain := range []string{"blendkit.com", "blenderkit.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

// isAllowedServer reports whether the server may be stored in the shared settings:
// a Blendkit server, a local development server, or the one given at the start by
// --server or BLENDKIT_SERVER.
func isAllowedServer(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && isBlendkitHost(u.Hostname()) ||
		isLoopback(u.Hostname()) ||
		Server != nil && server == strings.TrimRight(*Server, "/")
}

// resetDisallowedServer replaces a stored server which isAllowedServer refuses with
// the startup server. A new Client inherits settings of older ones, which accepted
// any address.
func resetDisallowedServer(store *settings.Store, startupServer string) error {
	stored := store.Snapshot().Shared.Server
	if isAllowedServer(stored) {
		return nil
	}
	BKLog.Printf("%s Stored server %q is not allowed, using %s", EmoWarning, stored, startupServer)
	_, err := store.PatchShared(&startupServer, nil)
	return err
}

// isServiceURL reports whether the URL belongs to Blendkit or the current server.
func isServiceURL(u *url.URL) bool {
	if u.Scheme == "https" && isBlendkitHost(u.Hostname()) {
		return true
	}
	server, err := url.Parse(getServer())
	return err == nil && u.Scheme == server.Scheme && strings.EqualFold(u.Host, server.Host)
}

// checkServiceURL returns an error if add-ons may not request the URL via the Client.
func checkServiceURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if !isServiceURL(u) {
		return fmt.Errorf("not a Blendkit address: %s://%s", u.Scheme, u.Host)
	}
	return nil
}

// serviceTransport sends the Authorization header only to Blendkit.
type serviceTransport struct{ http.RoundTripper }

func (t serviceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Authorization") != "" && !isServiceURL(req.URL) {
		req = req.Clone(req.Context())
		req.Header.Del("Authorization")
	}
	return t.RoundTripper.RoundTrip(req)
}

// checkBlenderExecutable returns an error if the program is not Blender or its fork.
func checkBlenderExecutable(path string) error {
	name := strings.ToLower(filepath.Base(path))
	if !filepath.IsAbs(path) || !strings.Contains(name, "blender") && !strings.Contains(name, "bforartists") {
		return fmt.Errorf("not a path of a Blender executable: %q", path)
	}
	return nil
}
