package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/blenderkit/blenderkit/client/internal/apispec"
)

func setClientVersion(t *testing.T, version string) {
	t.Helper()
	old := ClientVersion
	t.Cleanup(func() { ClientVersion = old })
	ClientVersion = version
}

func TestLocalRequests(t *testing.T) {
	const own = "http://localhost:62485"
	const site = "https://www.blendkit.com"
	token := clientToken
	setClientVersion(t, "1.14.0")
	t.Setenv("BLENDKIT_DEBUG", "")
	tests := []struct {
		name   string
		method string
		path   string
		host   string // localhost:62485 by default
		origin string
		site   string // Sec-Fetch-Site
		token  string
		body   string
		ctype  string
		want   int
	}{
		{name: "add-on", method: "POST", path: "/v1.14/report", token: token, want: 200},
		{name: "add-on unversioned", method: "POST", path: "/report", token: token, want: 200},
		{name: "add-on via IPv4", method: "POST", path: "/shutdown", host: "127.0.0.1:62485", token: token, want: 200},
		{name: "add-on GET", method: "GET", path: "/settings/get", token: token, want: 200},
		{name: "own page", method: "POST", path: "/settings/set", origin: own, site: "same-origin", token: token, want: 200},
		{name: "own page unlock", method: "POST", path: "/page/unlock", origin: own, site: "same-origin", want: 200},
		{name: "hello", method: "GET", path: "/hello", want: 200},
		{name: "hello from the website", method: "GET", path: "/hello", origin: site, site: "cross-site", want: 403},
		{name: "status page", method: "GET", path: "/", site: "none", want: 200},
		{name: "status page via IPv6", method: "GET", path: "/", host: "[::1]:62485", want: 200},
		{name: "status page HEAD", method: "HEAD", path: "/", want: 200},
		{name: "link to status page", method: "GET", path: "/", site: "cross-site", want: 403},
		{name: "favicon", method: "GET", path: "/favicon.ico", site: "same-origin", want: 200},
		{name: "login redirect", method: "GET", path: "/consumer/exchange/", site: "cross-site", want: 200},
		{name: "website status", method: "GET", path: "/bkclientjs/status", origin: site, site: "cross-site", want: 200},
		{name: "website preflight", method: "OPTIONS", path: "/v1.14/bkclientjs/get_asset", origin: site, want: 200},

		{name: "JSON", method: "POST", path: "/settings/set", token: token, body: "{}", ctype: "application/json", want: 200},
		{name: "JSON with charset", method: "POST", path: "/settings/set", token: token, body: "{}", ctype: "application/json; charset=utf-8", want: 200},
		{name: "type of GET", method: "GET", path: "/settings/get", token: token, body: "a=1", ctype: "text/plain", want: 200},
		{name: "website JSON", method: "POST", path: "/bkclientjs/get_asset", origin: site, site: "cross-site", body: "{}", ctype: "application/json", want: 200},

		{name: "text", method: "POST", path: "/settings/set", token: token, body: "{}", ctype: "text/plain", want: 415},
		{name: "form", method: "POST", path: "/settings/set", token: token, body: "a=1", ctype: "application/x-www-form-urlencoded", want: 415},
		{name: "no type", method: "POST", path: "/settings/set", token: token, body: "{}", want: 415},
		{name: "website text", method: "POST", path: "/bkclientjs/get_asset", origin: site, body: "{}", ctype: "text/plain", want: 415},
		{name: "website over HTTP", method: "GET", path: "/bkclientjs/status", origin: "http://www.blendkit.com", want: 403},
		{name: "website lookalike", method: "GET", path: "/bkclientjs/status", origin: "https://blendkit.com.example.com", want: 403},
		{name: "other local website", method: "GET", path: "/bkclientjs/status", origin: "http://localhost:8765", want: 403},
		{name: "null origin on website route", method: "GET", path: "/bkclientjs/status", origin: "null", want: 403},
		{name: "website route without origin", method: "GET", path: "/bkclientjs/status", want: 403},
		{name: "no token", method: "POST", path: "/v1.14/report", want: 401},
		{name: "wrong token", method: "POST", path: "/v1.14/report", token: "other", want: 401},
		{name: "own page without token", method: "POST", path: "/settings/set", origin: own, site: "same-origin", want: 401},
		{name: "website on other route", method: "POST", path: "/settings/set", origin: site, site: "cross-site", token: token, want: 403},
		{name: "other origin", method: "POST", path: "/v1.14/tools/run", origin: "https://example.com", token: token, want: 403},
		{name: "other local port", method: "POST", path: "/settings/set", origin: "http://localhost:8765", token: token, want: 403},
		{name: "null origin", method: "POST", path: "/settings/set", origin: "null", token: token, want: 403},
		{name: "cross-site GET", method: "GET", path: "/settings/get", site: "cross-site", token: token, want: 403},
		{name: "same-site GET", method: "GET", path: "/settings/get", site: "same-site", token: token, want: 403},
		{name: "unlock from other origin", method: "POST", path: "/page/unlock", origin: "https://example.com", want: 403},
		{name: "other host", method: "GET", path: "/", host: "example.com:62485", token: token, want: 403},
		{name: "other host on website route", method: "GET", path: "/bkclientjs/status", host: "example.com:62485", origin: site, want: 403},
		{name: "other port", method: "GET", path: "/", host: "localhost:80", want: 403},
		{name: "no port", method: "GET", path: "/", host: "localhost", want: 403},
		{name: "other method", method: "GET", path: "/v1.14/shutdown", token: token, want: 405},
		{name: "unknown path", method: "GET", path: "/unknown", token: token, want: 404},
		{name: "older API version", method: "POST", path: "/v1.13/report", token: token, want: 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reached := false
			handler := localRequests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }), "62485")

			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			req.Host = "localhost:62485"
			if tt.host != "" {
				req.Host = tt.host
			}
			for name, value := range map[string]string{"Origin": tt.origin, "Sec-Fetch-Site": tt.site, tokenHeader: tt.token, "Content-Type": tt.ctype} {
				if value != "" {
					req.Header.Set(name, value)
				}
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != tt.want || reached != (tt.want == 200) {
				t.Errorf("status = %d, reached = %v; want %d", rr.Code, reached, tt.want)
			}
		})
	}
}

// Every route without the token is listed here, so that opening another one is deliberate.
func TestRoutesWithoutToken(t *testing.T) {
	want := map[string]apispec.Access{
		"/":                     apispec.AccessOwnPage,
		"/dev":                  apispec.AccessOwnPage,
		"/consumer/exchange/":   apispec.AccessOpen,
		"/page/unlock":          apispec.AccessOwnPage,
		"/hello":                apispec.AccessOwnPage,
		"/bkclientjs/status":    apispec.AccessWebsite,
		"/bkclientjs/get_asset": apispec.AccessWebsite,
	}
	got := map[string]apispec.Access{}
	for _, route := range apispec.Routes() {
		if route.Access != apispec.AccessToken {
			got[route.Path] = route.Access
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("routes without the token = %v, want %v", got, want)
	}
}
