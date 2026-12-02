// Copyright 2026 Philterd, LLC.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package server

import (
	"crypto/subtle"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// DefaultHost is the address the server binds to unless told otherwise, so the
// UI and its API, which hold the gold standard's span text, are only reachable
// from the same machine.
const DefaultHost = "127.0.0.1"

// HostEnv names the environment variable that sets the address to bind to when
// --host is not given. The container image sets it, since a server bound to
// localhost inside a container cannot be reached through a published port.
const HostEnv = "PHILTERSCOPE_SERVE_HOST"

// TokenEnv names the environment variable holding the token the server
// requires on its endpoints.
const TokenEnv = "PHILTERSCOPE_SERVE_TOKEN"

// Access says who may use a server's endpoints.
type Access struct {
	// Token, when set, is required on every endpoint except the health,
	// readiness and metrics probes, which carry no audit data.
	Token string
	// Local is true when the server only listens on a loopback address. A
	// server that is not local and has no token refuses every request that
	// would change audit history.
	Local bool
}

// AccessFor returns the access rules for a server bound to host.
func AccessFor(host, token string) Access {
	return Access{Token: token, Local: IsLoopback(host)}
}

// IsLoopback reports whether a server bound to host only accepts connections
// from the same machine. An empty host binds every interface.
func IsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Protect wraps next so that requests are checked against access first.
func Protect(next http.Handler, access Access) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isProbe(r.URL.Path):
		case access.Token != "":
			if !hasToken(r, access.Token) {
				// The Basic challenge makes a browser ask for the token, and
				// it then sends it on the UI's own API calls as well.
				w.Header().Set("WWW-Authenticate", `Basic realm="Philter Scope"`)
				http.Error(w, "missing or wrong token", http.StatusUnauthorized)
				return
			}
		case !access.Local && changesHistory(r):
			http.Error(w, "set "+TokenEnv+" to change audit history on a server that is not bound to localhost", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listenAndServe serves mux on host and port behind the access rules for host.
func listenAndServe(host string, port int, token string, mux http.Handler) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	return http.ListenAndServe(addr, Protect(mux, AccessFor(host, token)))
}

func isProbe(path string) bool {
	return path == HealthPath || path == ReadyPath || path == MetricsPath
}

// changesHistory reports whether r could change stored audits. Only reads are
// let through, so an endpoint added later is covered without being listed.
func changesHistory(r *http.Request) bool {
	return r.Method != http.MethodGet && r.Method != http.MethodHead
}

// hasToken reports whether r carries token, either as a bearer token or as the
// password of Basic authentication, which is what a browser sends.
func hasToken(r *http.Request, token string) bool {
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		_, given, ok = r.BasicAuth()
	}
	return ok && subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1
}
