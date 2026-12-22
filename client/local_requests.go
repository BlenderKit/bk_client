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
	"crypto/subtle"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/blenderkit/blenderkit/client/internal/apispec"
)

// localRequests wraps the whole router and serves each route only to the callers
// declared by its Access in the apispec registry. Routes need the Client token
// unless declared otherwise, and paths missing from the registry are not served.
func localRequests(next http.Handler, port string) http.Handler {
	routes := map[string]apispec.Route{
		"/favicon.ico": {Methods: []string{http.MethodGet}, Access: apispec.AccessOwnPage},
	}
	for _, route := range apispec.Routes() {
		routes[route.Path] = route
		if route.Versioned {
			routes["/"+apiVersion()+route.Path] = route
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := func(status int, reason string) {
			BKLog.Printf("%s Request refused (%s): %s %q (host %q, origin %q)", EmoWarning, reason, r.Method, r.URL.Path, r.Host, r.Header.Get("Origin"))
			http.Error(w, reason, status)
		}

		if !isLocalHost(r.Host, port) {
			refuse(http.StatusForbidden, "Forbidden: unexpected host")
			return
		}
		method := r.Method
		if method == http.MethodHead {
			method = http.MethodGet // Handlers of GET serve HEAD as well.
		}
		// The origin is checked first, so that other pages do not learn which paths
		// and methods exist. The zero route of unknown paths is for own pages.
		route, found := routes[r.URL.Path]
		allowed := isOwnPageOrProgram(r)
		switch route.Access {
		case apispec.AccessWebsite:
			allowed = isWebsiteOrigin(r.Header.Get("Origin"))
		case apispec.AccessOpen:
			allowed = allowed || method == http.MethodGet
		}
		if !allowed {
			refuse(http.StatusForbidden, "Forbidden: unexpected origin")
			return
		}
		if !found {
			refuse(http.StatusNotFound, "Not found")
			return
		}
		if !contains(route.Methods, method) {
			w.Header().Set("Allow", strings.Join(route.Methods, ", "))
			refuse(http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if route.Access == apispec.AccessToken &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get(tokenHeader)), []byte(clientToken)) != 1 {
			refuse(http.StatusUnauthorized, "Missing or outdated "+tokenHeader)
			return
		}
		if method == http.MethodPost && r.ContentLength != 0 && !isJSON(r) {
			refuse(http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isJSON reports whether the body is declared as JSON, with or without a charset.
func isJSON(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "application/json"
}

// isWebsiteOrigin reports whether the origin is the Blendkit website. The website
// can be developed on a local server with BLENDKIT_DEBUG=1.
func isWebsiteOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "https" && (host == "blendkit.com" || strings.HasSuffix(host, ".blendkit.com")) {
		return true
	}
	return devDashboardEnabled() && u.Scheme == "http" && isLoopback(host)
}

func contains(list []string, item string) bool { // The Windows 7 build uses Go 1.20, without slices.
	for _, i := range list {
		if i == item {
			return true
		}
	}
	return false
}

// isLocalHost reports whether the Host header names this Client.
func isLocalHost(hostport, port string) bool {
	host, p, err := net.SplitHostPort(hostport)
	return err == nil && p == port && isLoopback(host)
}

func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

// isOwnPageOrProgram reports whether the request comes from a page served by this
// Client or from a program other than a browser. Browsers set these headers and
// pages cannot change them.
func isOwnPageOrProgram(r *http.Request) bool {
	if origins, ok := r.Header["Origin"]; ok {
		if len(origins) != 1 {
			return false
		}
		u, err := url.Parse(origins[0])
		if err != nil || u.Scheme != "http" || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	// Browsers send no Origin with some GET requests, but they send Sec-Fetch-Site.
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return true
	}
	return false
}
