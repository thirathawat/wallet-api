package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/thirathawat/wallet-api/internal/api"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func TestWalletPreconditions(t *testing.T) {
	const collection = "/api/v1/wallets"
	const item = collection + "/7"
	const user = "/api/v1/users/8/wallets"

	tests := []struct {
		name      string
		method    string
		path      string
		headers   http.Header
		want      int
		wantCalls []string
	}{
		{name: "existing list", method: "GET", path: collection, headers: http.Header{"If-None-Match": {"*"}}, want: 304, wantCalls: []string{"list"}},
		{name: "existing user list", method: "HEAD", path: user, headers: http.Header{"If-None-Match": {"*"}}, want: 304, wantCalls: []string{"list"}},
		{name: "existing item", method: "GET", path: item, headers: http.Header{"If-None-Match": {"*"}}, want: 304, wantCalls: []string{"fetch"}},
		{name: "item headers", method: "HEAD", path: item, headers: http.Header{"If-None-Match": {"*"}}, want: 304, wantCalls: []string{"fetch"}},
		{name: "no current validator", method: "GET", path: item, headers: http.Header{"If-Match": {`"old"`}}, want: 412, wantCalls: []string{"fetch"}},
		{name: "mixed tag list", method: "GET", path: item, headers: http.Header{"If-None-Match": {`W/"a,b", , "two"`}}, want: 200, wantCalls: []string{"fetch"}},
		{name: "condition order", method: "GET", path: item, headers: http.Header{"If-Match": {`"old"`}, "If-None-Match": {"*"}}, want: 412, wantCalls: []string{"fetch"}},
		{name: "invalid wildcard list", method: "GET", path: collection, headers: http.Header{"If-Match": {`*, "extra"`}}, want: 400, wantCalls: []string{"list"}},
		{name: "existing collection", method: "POST", path: collection, headers: http.Header{"If-None-Match": {"*"}}, want: 412},
		{name: "create with match", method: "POST", path: collection, headers: http.Header{"If-Match": {"*"}}, want: 201, wantCalls: []string{"create"}},
		{name: "replace with stale tag", method: "PUT", path: item, headers: http.Header{"If-Match": {`"old"`}}, want: 412, wantCalls: []string{"fetch"}},
		{name: "replace if absent", method: "PUT", path: item, headers: http.Header{"If-None-Match": {"*"}}, want: 412, wantCalls: []string{"fetch"}},
		{name: "replace if present", method: "PUT", path: item, headers: http.Header{"If-Match": {"*"}}, want: 204, wantCalls: []string{"update"}},
		{name: "delete with stale tag", method: "DELETE", path: item, headers: http.Header{"If-Match": {`W/"version"`}}, want: 412, wantCalls: []string{"fetch"}},
		{name: "delete if absent", method: "DELETE", path: item, headers: http.Header{"If-None-Match": {"*"}}, want: 412, wantCalls: []string{"fetch"}},
		{name: "delete if present", method: "DELETE", path: item, headers: http.Header{"If-Match": {"*"}}, want: 204, wantCalls: []string{"delete"}},
		{name: "unquoted tag", method: "DELETE", path: item, headers: http.Header{"If-None-Match": {"invalid"}}, want: 400},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &stubWallets{item: storedWallet()}
			req := httptest.NewRequest(test.method, test.path, strings.NewReader(walletBody))
			req.Header = test.headers.Clone()
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			newServer(t, store, api.Config{}).ServeHTTP(rec, req)

			if rec.Code != test.want {
				t.Errorf("ServeHTTP(%s %s) for %s returned status %d, want %d", test.method, test.path, test.name, rec.Code, test.want)
			}
			if diff := cmp.Diff(test.wantCalls, store.calls); diff != "" {
				t.Errorf("ServeHTTP(%s %s) for %s store calls (-want +got)\n%s", test.method, test.path, test.name, diff)
			}
			if rec.Code == http.StatusNotModified && rec.Body.Len() != 0 {
				t.Errorf("ServeHTTP(%s %s) for %s returned a body with 304", test.method, test.path, test.name)
			}
		})
	}
}

func TestPreconditionsRespectMissingWallet(t *testing.T) {
	for _, method := range []string{"GET", "HEAD", "PUT", "DELETE"} {
		req := httptest.NewRequest(method, "/api/v1/wallets/17", strings.NewReader(walletBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-None-Match", "*")
		rec := httptest.NewRecorder()
		store := &stubWallets{err: wallet.ErrNotFound}
		newServer(t, store, api.Config{}).ServeHTTP(rec, req)
		if diff := cmp.Diff([]string{"fetch"}, store.calls); diff != "" {
			t.Errorf("ServeHTTP(%s %s) with If-None-Match * store calls (-want +got)\n%s", method, req.URL, diff)
		}
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s with If-None-Match * returned %d, want 404", method, req.URL, rec.Code)
		}
	}
}
