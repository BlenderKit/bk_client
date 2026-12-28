package apispec

import (
	"fmt"
	"strings"
)

// Markdown renders the route registry as a human-readable Markdown document.
//
// Args:
//
//	version: Full Client version, e.g. "1.9.0".
//
// Returns:
//
//	The generated Markdown document as a string.
func Markdown(version string) string {
	var b strings.Builder

	b.WriteString("# Blendkit-Client API\n\n")
	b.WriteString("> Generated from `internal/apispec` by `cmd/apidocgen`. Do not edit by hand.\n\n")
	fmt.Fprintf(&b, "**Client version:** `%s`\n\n", version)
	b.WriteString("The Client is a local HTTP server (default port **62485**) that bridges Blendkit ")
	b.WriteString("DCC add-ons (Blender, Godot, and embedders such as Maya and Rhino) with the ")
	b.WriteString("Blendkit web service.\n\n")
	b.WriteString("Most endpoints are registered twice: once under the bare path (e.g. `/report`) and ")
	b.WriteString("once under a versioned prefix matching the running Client's major.minor version ")
	b.WriteString("(e.g. `/vX.Y/report`). Both are equivalent; only the bare paths are documented below.\n\n")
	b.WriteString("A machine-readable [OpenAPI 3.1 spec](openapi.json) is generated alongside this file. ")
	b.WriteString("Import it into Postman/Insomnia, render it with Swagger UI/Redoc, or generate client SDKs from it.\n\n")

	b.WriteString(authorizationDoc)

	// Index.
	b.WriteString("## Endpoints by group\n\n")
	routesByTag := groupByTag()
	for _, tag := range Tags {
		routes := routesByTag[tag]
		if len(routes) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### %s\n\n", tag)
		b.WriteString("| Method | Path | Access | Versioned | API key | Summary | Request body |\n")
		b.WriteString("|---|---|---|:---:|:---:|---|---|\n")
		for _, r := range routes {
			versioned := ""
			if r.Versioned {
				versioned = "✓"
			}
			auth := ""
			if r.RequiresAPIKey {
				auth = "🔑"
			}
			req := "—"
			if r.RequestType != "" {
				req = "`" + r.RequestType + "`"
			}
			fmt.Fprintf(&b, "| %s | `%s` | %s | %s | %s | %s | %s |\n",
				strings.Join(r.Methods, ", "), r.Path, accessName(r.Access), versioned, auth, r.Summary, req)
		}
		b.WriteString("\n")
	}

	// Details.
	b.WriteString("## Endpoint details\n\n")
	for _, tag := range Tags {
		routes := routesByTag[tag]
		if len(routes) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### %s\n\n", tag)
		for _, r := range routes {
			fmt.Fprintf(&b, "#### `%s %s`\n\n", strings.Join(r.Methods, " / "), r.Path)
			if r.Deprecated {
				b.WriteString("> **Deprecated.** Kept for backward compatibility; use the universal endpoint noted below instead.\n\n")
			}
			b.WriteString(r.Description + "\n\n")
			fmt.Fprintf(&b, "- **Handler:** `%s`\n", r.Handler)
			if r.Versioned {
				fmt.Fprintf(&b, "- **Versioned alias:** `/vX.Y%s`\n", r.Path)
			}
			if r.RequestType != "" {
				fmt.Fprintf(&b, "- **Request body:** JSON `%s` (Go struct in package main)\n", r.RequestType)
			}
			if r.RequestNote != "" {
				fmt.Fprintf(&b, "- **Request notes:** %s\n", r.RequestNote)
			}
			if r.RequiresAPIKey {
				b.WriteString("- **Auth:** requires a logged-in Blendkit API key\n")
			}
			b.WriteString("\n")
		}
	}

	return b.String()
}

const authorizationDoc = "## Authorization\n" +
	"\n" +
	"The Client generates a random token at each start. Requests have to carry it in the\n" +
	"`Blendkit-Client-Token` header, unless the endpoint has another access listed below.\n" +
	"Other requests are answered with 401.\n" +
	"\n" +
	"The token is in a file readable only by the user, named by the port of the Client:\n" +
	"\n" +
	"1. `<client directory>/tokens/<port>`, where the client directory is\n" +
	"   `%LOCALAPPDATA%\\blendkit_client` on Windows and `$XDG_DATA_HOME/blendkit_client`\n" +
	"   (by default `~/.local/share/blendkit_client`) elsewhere\n" +
	"2. `<temporary directory>/blendkit_client/tokens/<port>`, used when the former is not\n" +
	"   writable. The temporary directory is `%TEMP%` on Windows, `$TMPDIR` on macOS and\n" +
	"   `$XDG_RUNTIME_DIR` elsewhere.\n" +
	"\n" +
	"Read the file for each request, as the token changes when the Client restarts.\n" +
	"\n" +
	"Before a request, call `GET /hello` without the token on the same connection:\n" +
	"\n" +
	"1. Send new random text in the `Blendkit-Client-Challenge` header.\n" +
	"2. After the response, read the token file and compute\n" +
	"   `hex(HMAC-SHA256(token, challenge + \":\" + port))`, with the token as in the file.\n" +
	"3. Continue with the token only if it equals the `Blendkit-Client-Proof` response header.\n" +
	"\n" +
	"Older Clients answer `/hello` with 404.\n" +
	"\n" +
	"The body of a POST request has to have the `application/json` content type, optionally\n" +
	"with a charset. Other types are answered with 415.\n" +
	"\n" +
	""

func accessName(a Access) string {
	if a == AccessToken {
		return "token"
	}
	return string(a)
}

func groupByTag() map[string][]Route {
	out := map[string][]Route{}
	for _, r := range Routes() {
		out[r.Tag] = append(out[r.Tag], r)
	}
	return out
}
