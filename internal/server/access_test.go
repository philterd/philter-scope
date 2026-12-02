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
