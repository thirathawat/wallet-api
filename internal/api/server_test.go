package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/thirathawat/wallet-api/internal/api"
)

func TestProductionRejectsInvalidToken(t *testing.T) {
	tests := []struct {
		name  string
		token string
	}{
		{name: "missing"},
		{name: "contains whitespace", token: "A token with spaces"},
		{name: "misplaced padding", token: "bad=padding"},
	}
	for _, test := range tests {
		if _, err := api.New(&stubWallets{}, api.Config{Production: true, BearerToken: test.token}); err == nil {
			t.Errorf("New with %s token succeeded, want configuration error", test.name)
		}
	}
}

func TestProductionProtectsWallets(t *testing.T) {
	const token = "service-credential"
	tests := []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/v1/wallets"},
		{method: http.MethodGet, path: "/api/v1/users/1/wallets"},
		{method: http.MethodGet, path: "/api/v1/wallets/1"},
		{method: http.MethodHead, path: "/api/v1/wallets"},
		{method: http.MethodHead, path: "/api/v1/users/1/wallets"},
		{method: http.MethodHead, path: "/api/v1/wallets/1"},
		{method: http.MethodPost, path: "/api/v1/wallets"},
		{method: http.MethodPut, path: "/api/v1/wallets/1"},
		{method: http.MethodDelete, path: "/api/v1/wallets/1"},
	}
	for _, test := range tests {
		stub := &stubWallets{}
		server := newServer(t, stub, api.Config{Production: true, BearerToken: token})
		req := httptest.NewRequest(test.method, test.path, nil)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || len(stub.calls) != 0 {
			t.Errorf("%s %s without credentials = (%d, %q), want 401 without store access", test.method, test.path, rec.Code, stub.calls)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s Cache-Control = %q, want no-store", test.method, test.path, got)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != `Bearer realm="wallet-api"` {
			t.Errorf("%s %s challenge = %q, want wallet-api Bearer challenge", test.method, test.path, got)
		}
	}
}

func TestAuthenticatedList(t *testing.T) {
	const token = "service-credential"
	stub := &stubWallets{}
	server := newServer(t, stub, api.Config{Production: true, BearerToken: token})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/wallets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !cmp.Equal(stub.calls, []string{"list"}) {
		t.Errorf("authorized GET wallets = (%d, %q), want 200 and list", rec.Code, stub.calls)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET wallets Cache-Control = %q, want no-store", got)
	}
	if !stub.hasDeadline {
		t.Error("GET wallets reached List without a deadline")
	}
}

func TestProbes(t *testing.T) {
	unavailable := errors.New("private database issue")
	tests := []struct {
		name  string
		path  string
		err   error
		want  int
		calls []string
	}{
		{name: "live", path: "/healthz", err: unavailable, want: 204},
		{name: "ready", path: "/readyz", want: 204, calls: []string{"ready"}},
		{name: "database unavailable", path: "/readyz", err: unavailable, want: 503, calls: []string{"ready"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stub := &stubWallets{err: test.err}
			server := newServer(t, stub, api.Config{Production: true, BearerToken: "test"})
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.path, nil))
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("GET %s (%s) Cache-Control = %q, want no-store", test.path, test.name, got)
			}
			if rec.Code != test.want || !cmp.Equal(stub.calls, test.calls) || rec.Body.Len() != 0 {
				t.Errorf("GET %s (%s) = (%d, %q, %q), want (%d, %q, empty body)", test.path, test.name, rec.Code, stub.calls, rec.Body, test.want, test.calls)
			}
		})
	}
}

func TestSwaggerAvailability(t *testing.T) {
	prod := api.Config{Production: true, BearerToken: "test"}
	for _, path := range []string{"/swagger/index.html", "/swagger/doc.json", "/swagger/doc.yaml", "/swagger/local.json"} {
		local := httptest.NewRecorder()
		newServer(t, &stubWallets{}, api.Config{}).ServeHTTP(local, httptest.NewRequest(http.MethodGet, path, nil))
		if local.Code != http.StatusOK {
			t.Errorf("local GET %s status = %d, want 200", path, local.Code)
		}
		remote := httptest.NewRecorder()
		newServer(t, &stubWallets{}, prod).ServeHTTP(remote, httptest.NewRequest(http.MethodGet, path, nil))
		if remote.Code != http.StatusNotFound || strings.Contains(remote.Body.String(), "openapi") {
			t.Errorf("production GET %s status = %d, want 404 without the specification", path, remote.Code)
		}
	}
}

func TestWalletMethods(t *testing.T) {
	tests := []struct {
		method string
		path   string
		want   int
	}{
		{method: http.MethodPatch, path: "/api/v1/wallets", want: 405},
		{method: http.MethodPatch, path: "/api/v1/wallets/7", want: 405},
		{method: http.MethodDelete, path: "/api/v1/users/7/wallets", want: 405},
		{method: http.MethodOptions, path: "/api/v1/wallets", want: 204},
		{method: http.MethodOptions, path: "/api/v1/wallets/7", want: 204},
	}
	for _, test := range tests {
		rec := serve(t, &stubWallets{}, test.method, test.path, "")
		if rec.Code != test.want || !strings.Contains(rec.Header().Get("Allow"), "GET") {
			t.Errorf("%s %s = (%d, Allow %q), want %d and Allow including GET", test.method, test.path, rec.Code, rec.Header().Get("Allow"), test.want)
		}
	}
}

func TestWalletHEAD(t *testing.T) {
	for _, path := range []string{"/api/v1/wallets", "/api/v1/wallets/7", "/api/v1/users/1/wallets"} {
		rec := serve(t, &stubWallets{item: storedWallet()}, http.MethodHead, path, "")
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("HEAD %s = (%d, %q), want 200 and application/json", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

func TestProductionLog(t *testing.T) {
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	const token = "private-credential"
	cfg := api.Config{Production: true, BearerToken: token}
	stub := &stubWallets{err: errors.New("private database details")}
	server := newServer(t, stub, cfg)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/wallets/82445?debug=private-query", strings.NewReader("private-body"))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)

	type requestFields struct {
		Method string
		Route  string
		Status int
	}
	var entry struct {
		requestFields
		DurationMs *int64 `json:"durationMs"`
	}
	if err := json.Unmarshal(log.Bytes(), &entry); err != nil {
		t.Fatalf("ServeHTTP(GET /api/v1/wallets/:id) produced an invalid production log entry (%T)", err)
	}
	want := requestFields{Method: "GET", Route: "/api/v1/wallets/:id", Status: 500}
	if entry.requestFields != want {
		t.Errorf("ServeHTTP(GET /api/v1/wallets/:id) logged incorrect request fields, want %+v", want)
	}
	if entry.DurationMs == nil || *entry.DurationMs < 0 {
		t.Error("ServeHTTP(GET /api/v1/wallets/:id) must log a nonnegative durationMs")
	}
	if strings.Contains(log.String(), "private") || strings.Contains(log.String(), "/82445") {
		t.Error("ServeHTTP(GET /api/v1/wallets/:id) logged sensitive data")
	}
}

func newServer(t *testing.T, store api.Wallets, cfg api.Config) http.Handler {
	t.Helper()
	server, err := api.New(store, cfg)
	if err != nil {
		t.Fatalf("constructing API server: %v", err)
	}
	return server
}
