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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/philterd/philterscope/pkg/model"
)

const auditPath = "/api/audit?id=507f1f77bcf86cd799439011"

func TestIsLoopback(t *testing.T) {
	tests := map[string]bool{
		"127.0.0.1":        true,
		"127.0.0.2":        true,
		"::1":              true,
		"localhost":        true,
		"LOCALHOST":        true,
		"":                 false,
		"0.0.0.0":          false,
		"::":               false,
		"192.168.1.20":     false,
		"philter.internal": false,
	}
	for host, want := range tests {
		if got := IsLoopback(host); got != want {
			t.Errorf("IsLoopback(%q) = %v, want %v", host, got, want)
		}
	}
}

func serve(h http.Handler, method, target, body string, auth func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	// Addressed the way a browser on the same machine would, since a server
	// bound to localhost refuses any other Host.
	req.Host = "localhost:5000"
	if auth != nil {
		auth(req)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

// writes are the requests that change audit history.
var writes = []struct{ method, target, body string }{
	{http.MethodDelete, auditPath, ""},
	{http.MethodPost, "/api/audit/recommendation/resolve?id=507f1f77bcf86cd799439011&rec=r1", ""},
	{http.MethodPost, "/api/audit/recommendation/dismiss?id=507f1f77bcf86cd799439011&rec=r1", ""},
	{http.MethodPost, "/api/audit/notes?id=507f1f77bcf86cd799439011", `{"notes":"x"}`},
}

func TestLocalServerWithoutTokenIsOpen(t *testing.T) {
	store := &mockStorage{}
	h := Protect(NewServerMux(store, false), AccessFor(DefaultHost, ""))

	if w := serve(h, http.MethodGet, "/api/history", "", nil); w.Code != http.StatusOK {
		t.Errorf("GET /api/history: got %d, want 200", w.Code)
	}
	if w := serve(h, http.MethodDelete, auditPath, "", nil); w.Code != http.StatusNoContent {
		t.Errorf("DELETE: got %d, want 204", w.Code)
	}
	if !store.deleteCalled {
		t.Error("DELETE on a local server did not reach storage")
	}
}

func TestOpenServerWithoutTokenRefusesWrites(t *testing.T) {
	store := &mockStorage{}
	h := Protect(NewServerMux(store, false), AccessFor("0.0.0.0", ""))

	for _, req := range writes {
		w := serve(h, req.method, req.target, req.body, nil)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: got %d, want 403", req.method, req.target, w.Code)
		}
		if !strings.Contains(w.Body.String(), TokenEnv) {
			t.Errorf("%s %s: refusal does not name %s: %q", req.method, req.target, TokenEnv, w.Body.String())
		}
	}
	if store.deleteCalled || store.resolveCalled || store.dismissCalled || store.saveNotesCalled {
		t.Error("a refused request reached storage")
	}

	// Reads still work.
	for _, path := range []string{"/", "/api/history", auditPath, HealthPath, ReadyPath, MetricsPath} {
		if w := serve(h, http.MethodGet, path, "", nil); w.Code != http.StatusOK {
			t.Errorf("GET %s: got %d, want 200", path, w.Code)
		}
	}
}

func TestTokenIsRequired(t *testing.T) {
	const token = "s3cret"
	store := &mockStorage{}
	h := Protect(NewServerMux(store, false), AccessFor("0.0.0.0", token))

	for _, path := range []string{"/", "/api/history", auditPath} {
		w := serve(h, http.MethodGet, path, "", nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without token: got %d, want 401", path, w.Code)
		}
		if got := w.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic ") {
			t.Errorf("GET %s without token: WWW-Authenticate = %q, want a Basic challenge", path, got)
		}
		if w := serve(h, http.MethodGet, path, "", bearer("wrong")); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with a wrong token: got %d, want 401", path, w.Code)
		}
	}
	for _, req := range writes {
		if w := serve(h, req.method, req.target, req.body, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token: got %d, want 401", req.method, req.target, w.Code)
		}
	}
	if store.deleteCalled || store.resolveCalled || store.dismissCalled || store.saveNotesCalled {
		t.Error("a request without the token reached storage")
	}

	// The probes carry no audit data and stay open, so runtimes need no token.
	for _, path := range []string{HealthPath, ReadyPath, MetricsPath} {
		if w := serve(h, http.MethodGet, path, "", nil); w.Code != http.StatusOK {
			t.Errorf("GET %s without token: got %d, want 200", path, w.Code)
		}
	}

	if w := serve(h, http.MethodGet, "/api/history", "", bearer(token)); w.Code != http.StatusOK {
		t.Errorf("GET /api/history with bearer token: got %d, want 200", w.Code)
	}
	// A browser answers the Basic challenge; the token is the password.
	basic := func(r *http.Request) { r.SetBasicAuth("anyone", token) }
	if w := serve(h, http.MethodGet, "/api/history", "", basic); w.Code != http.StatusOK {
		t.Errorf("GET /api/history with basic auth: got %d, want 200", w.Code)
	}
	for _, req := range writes {
		if w := serve(h, req.method, req.target, req.body, bearer(token)); w.Code/100 != 2 {
			t.Errorf("%s %s with token: got %d, want 2xx", req.method, req.target, w.Code)
		}
	}
	if !store.deleteCalled || !store.resolveCalled || !store.dismissCalled || !store.saveNotesCalled {
		t.Error("a request with the token did not reach storage")
	}
}

func TestTokenGuardsStandaloneReport(t *testing.T) {
	mux, err := NewStandaloneServerMux(model.AuditResult{Notes: "golden span text"}, false)
	if err != nil {
		t.Fatal(err)
	}
	h := Protect(mux, AccessFor(DefaultHost, "s3cret"))

	w := serve(h, http.MethodGet, "/", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("GET / without token: got %d, want 401", w.Code)
	}
	if strings.Contains(w.Body.String(), "golden span text") {
		t.Error("the report was served without the token")
	}
	if w := serve(h, http.MethodGet, "/", "", bearer("s3cret")); w.Code != http.StatusOK {
		t.Errorf("GET / with token: got %d, want 200", w.Code)
	}
}

func withHeaders(headers map[string]string) func(*http.Request) {
	return func(r *http.Request) {
		for k, v := range headers {
			if k == "Host" {
				r.Host = v
				continue
			}
			r.Header.Set(k, v)
		}
	}
}

// A page re-pointed at 127.0.0.1 by DNS rebinding still names its own domain in
// Host, so a local server without a token refuses it.
func TestLocalServerRefusesOtherHosts(t *testing.T) {
	h := Protect(NewServerMux(&mockStorage{}, false), AccessFor(DefaultHost, ""))

	for _, host := range []string{"localhost:5000", "LOCALHOST", "127.0.0.1:5000", "[::1]:5000", "::1"} {
		if w := serve(h, http.MethodGet, "/api/history", "", withHeaders(map[string]string{"Host": host})); w.Code != http.StatusOK {
			t.Errorf("GET with Host %q: got %d, want 200", host, w.Code)
		}
	}
	for _, host := range []string{"rebind.example:5000", "rebind.example", "192.168.1.20:5000"} {
		w := serve(h, http.MethodGet, "/api/history", "", withHeaders(map[string]string{"Host": host}))
		if w.Code != http.StatusForbidden {
			t.Errorf("GET with Host %q: got %d, want 403", host, w.Code)
		}
	}
	// The probes carry no audit data, so a probe addressed by another name still works.
	if w := serve(h, http.MethodGet, HealthPath, "", withHeaders(map[string]string{"Host": "rebind.example"})); w.Code != http.StatusOK {
		t.Errorf("GET %s with another Host: got %d, want 200", HealthPath, w.Code)
	}

	// With a token, the Host is not checked, so a reverse proxy can forward its own.
	h = Protect(NewServerMux(&mockStorage{}, false), AccessFor(DefaultHost, "s3cret"))
	auth := func(r *http.Request) { r.Host = "scope.example"; bearer("s3cret")(r) }
	if w := serve(h, http.MethodGet, "/api/history", "", auth); w.Code != http.StatusOK {
		t.Errorf("GET with a token and another Host: got %d, want 200", w.Code)
	}
}

// A page on another site can post a form to the server, and the browser sends a
// saved Basic password with it, so cross-site writes are refused in every mode.
func TestCrossSiteWritesAreRefused(t *testing.T) {
	crossSite := []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Origin": "https://attacker.example"},
	}
	for name, access := range map[string]Access{
		"local":      AccessFor(DefaultHost, ""),
		"with token": AccessFor("0.0.0.0", "s3cret"),
	} {
		store := &mockStorage{}
		h := Protect(NewServerMux(store, false), access)
		for _, headers := range crossSite {
			for _, req := range writes {
				w := serve(h, req.method, req.target, req.body, func(r *http.Request) {
					withHeaders(headers)(r)
					r.SetBasicAuth("anyone", "s3cret")
				})
				if w.Code != http.StatusForbidden {
					t.Errorf("%s: %s %s with %v: got %d, want 403", name, req.method, req.target, headers, w.Code)
				}
			}
		}
		if store.deleteCalled || store.resolveCalled || store.dismissCalled || store.saveNotesCalled {
			t.Errorf("%s: a cross-site write reached storage", name)
		}

		// The UI's own requests are same-origin.
		same := func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Origin", "http://localhost:5000")
			r.SetBasicAuth("anyone", "s3cret")
		}
		if w := serve(h, http.MethodPost, "/api/audit/notes?id=507f1f77bcf86cd799439011", `{"notes":"x"}`, same); w.Code != http.StatusOK {
			t.Errorf("%s: same-origin POST: got %d, want 200", name, w.Code)
		}
	}
}

func TestBearerSchemeIsCaseInsensitive(t *testing.T) {
	h := Protect(NewServerMux(&mockStorage{}, false), AccessFor("0.0.0.0", "s3cret"))
	for _, scheme := range []string{"Bearer", "bearer", "BEARER"} {
		auth := func(r *http.Request) { r.Header.Set("Authorization", scheme+" s3cret") }
		if w := serve(h, http.MethodGet, "/api/history", "", auth); w.Code != http.StatusOK {
			t.Errorf("%q scheme: got %d, want 200", scheme, w.Code)
		}
	}
}

func TestDisplayURL(t *testing.T) {
	tests := map[string]string{
		"127.0.0.1":    "http://127.0.0.1:5000",
		"0.0.0.0":      "http://localhost:5000",
		"::":           "http://localhost:5000",
		"":             "http://localhost:5000",
		"192.168.1.20": "http://192.168.1.20:5000",
		"::1":          "http://[::1]:5000",
	}
	for host, want := range tests {
		if got := DisplayURL(host, 5000); got != want {
			t.Errorf("DisplayURL(%q) = %q, want %q", host, got, want)
		}
	}
}
