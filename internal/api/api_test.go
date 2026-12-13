package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/thirathawat/wallet-api/internal/api"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func TestList(t *testing.T) {
	tests := []struct {
		name string
		path string
		want wallet.Filter
	}{
		{name: "all", path: "/api/v1/wallets?userId=9"},
		{name: "first type", path: "/api/v1/wallets?walletType=Credit+Card&walletType=Savings", want: wallet.Filter{Type: "Credit Card"}},
		{name: "query alias", path: "/api/v1/wallets?wallet_type=Savings", want: wallet.Filter{Type: "Savings"}},
		{name: "explicit empty", path: "/api/v1/wallets?walletType=&wallet_type=Savings"},
		{name: "user", path: "/api/v1/users/001/wallets", want: wallet.Filter{UserID: "001"}},
		{name: "both", path: "/api/v1/users/1/wallets?walletType=Crypto%20Wallet", want: wallet.Filter{UserID: "1", Type: "Crypto Wallet"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stub := &stubWallets{rows: []wallet.Wallet{{
				ID:        7,
				UserID:    1,
				UserName:  "Jo",
				Name:      "Rainy day",
				Type:      "Savings",
				Balance:   "15.5",
				CreatedAt: time.Date(2024, time.March, 25, 14, 19, 0, 729237000, time.UTC),
			}}}
			rec := serve(t, stub, http.MethodGet, test.path, "")

			test.want.Limit = 51
			if diff := cmp.Diff(test.want, stub.filter); diff != "" {
				t.Errorf("List filter for GET %s (-want +got)\n%s", test.path, diff)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200, body %s", test.path, rec.Code, rec.Body)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("GET %s Content-Type = %q, want application/json", test.path, got)
			}
			want := map[string]any{
				"apiVersion": "v1",
				"data": map[string]any{"items": []any{map[string]any{
					"id": "7", "userId": 1.0, "userName": "Jo", "walletName": "Rainy day",
					"walletType": "Savings", "balance": 15.5, "createdAt": "2024-03-25T14:19:00.729237Z",
				}}},
			}
			if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
				t.Errorf("GET %s body (-want +got)\n%s", test.path, diff)
			}
		})
	}
}

func TestListEmptyUserID(t *testing.T) {
	const path = "/api/v1/users//wallets"
	stub := &stubWallets{}
	rec := serve(t, stub, http.MethodGet, path, "")
	if rec.Code != http.StatusBadRequest || len(stub.calls) != 0 {
		t.Errorf("GET %s status = %d, store calls = %q, want 400 without a call", path, rec.Code, stub.calls)
	}
}

func TestListNoMatches(t *testing.T) {
	const path = "/api/v1/users/88/wallets"
	rec := serve(t, &stubWallets{}, http.MethodGet, path, "")
	if rec.Code != http.StatusOK {
		t.Errorf("GET %s status = %d, want 200", path, rec.Code)
	}
	want := map[string]any{"apiVersion": "v1", "data": map[string]any{"items": []any{}}}
	if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
		t.Errorf("GET %s body (-want +got)\n%s", path, diff)
	}
}

func TestListFailure(t *testing.T) {
	for _, test := range []struct{ name, path string }{
		{name: "all", path: "/api/v1/wallets"},
		{name: "by user", path: "/api/v1/users/17/wallets"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := test.path
			stub := &stubWallets{err: errors.New("pq: private diagnostic")}
			rec := serve(t, stub, http.MethodGet, path, "")

			if rec.Code != http.StatusInternalServerError {
				t.Errorf("GET %s status = %d, want 500", path, rec.Code)
			}
			want := map[string]any{
				"apiVersion": "v1",
				"error":      map[string]any{"code": 500.0, "message": "Internal Server Error"},
			}
			if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
				t.Errorf("GET %s error body (-want +got)\n%s", path, diff)
			}
		})
	}
}

func TestErrorMediaType(t *testing.T) {
	const path = "/api/v1/wallets"
	tests := []struct {
		accept string
		want   string
	}{
		{accept: "*/*", want: "application/json"},
		{accept: "application/json;q=0, application/problem+json;", want: "application/problem+json"},
		{accept: "application/json;q=0; , application/problem+json; ;q=1; ;", want: "application/problem+json"},
		{accept: `text/html; title="x;;y,,z";, application/problem+json;;`, want: "application/problem+json"},
		{accept: "application/problem+json", want: "application/problem+json"},
		{accept: "application/problem+json;q=0, application/json", want: "application/json"},
		{accept: "application/json;q=0.3, application/problem+json;q=0.8", want: "application/problem+json"},
		{accept: ", application/problem+json,", want: "application/problem+json"},
		{accept: "application/json;q=0,, application/problem+json", want: "application/problem+json"},
		{accept: "application/json;q=0, , \t, application/problem+json", want: "application/problem+json"},
		{accept: `text/html;p="a,,b",, application/problem+json`, want: "application/problem+json"},
		{accept: "application/json;q=0,*/*;q=1", want: "application/problem+json"},
		{accept: "application/problem+json;q=0,*/*;q=1", want: "application/json"},
	}
	for _, test := range tests {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept", test.accept)
		rec := httptest.NewRecorder()
		newServer(t, &stubWallets{err: context.DeadlineExceeded}, api.Config{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Content-Type") != test.want {
			t.Errorf("GET %s accepting %q returned (%d, %q), want (503, %q)", path, test.accept, rec.Code, rec.Header().Get("Content-Type"), test.want)
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Accept") {
			t.Errorf("GET %s with Accept %q lacks Vary: Accept", path, test.accept)
		}
	}
}

func TestMultipleAcceptHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/missing", nil)
	req.Header.Add("Accept", "application/json;q=0,")
	req.Header.Add("Accept", "")
	req.Header.Add("Accept", "application/problem+json")
	rec := httptest.NewRecorder()
	newServer(t, &stubWallets{}, api.Config{}).ServeHTTP(rec, req)
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" || rec.Code != http.StatusNotFound {
		t.Errorf("GET /missing with split Accept fields returned (%d, %q), want 404 and application/problem+json", rec.Code, got)
	}
}

func TestProblemDetails(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/missing", nil)
	req.Header.Set("Accept", "application/problem+json")
	rec := httptest.NewRecorder()
	newServer(t, &stubWallets{}, api.Config{}).ServeHTTP(rec, req)
	want := map[string]any{"type": "about:blank", "title": "Not Found", "status": 404.0, "detail": "Not Found"}
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /missing status = %d, want 404", rec.Code)
	}
	if diff := cmp.Diff(want, decodeBody(t, rec)); diff != "" {
		t.Errorf("GET /missing problem (-want +got)\n%s", diff)
	}
}

func TestListInvalidFilter(t *testing.T) {
	const path = "/api/v1/wallets?walletType=Other"
	rec := serve(t, &stubWallets{err: wallet.ErrInvalid}, http.MethodGet, path, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("GET %s status = %d, want 400", path, rec.Code)
	}
}

type stubWallets struct {
	hasDeadline bool
	calls       []string
	item        wallet.Wallet
	id          int
	filter      wallet.Filter
	rows        []wallet.Wallet
	err         error
}

func (s *stubWallets) CheckReady(context.Context) error {
	s.calls = append(s.calls, "ready")
	return s.err
}

func (s *stubWallets) List(ctx context.Context, filter wallet.Filter) ([]wallet.Wallet, error) {
	s.calls = append(s.calls, "list")
	_, s.hasDeadline = ctx.Deadline()
	s.filter = filter
	return s.rows, s.err
}

func (s *stubWallets) Fetch(_ context.Context, id int) (wallet.Wallet, error) {
	s.calls = append(s.calls, "fetch")
	s.id = id
	return s.item, s.err
}

func (s *stubWallets) Create(_ context.Context, item wallet.Wallet) (wallet.Wallet, error) {
	s.calls = append(s.calls, "create")
	s.item = item
	return storedWallet(), s.err
}

func (s *stubWallets) Update(_ context.Context, item wallet.Wallet) error {
	s.calls = append(s.calls, "update")
	s.item = item
	return s.err
}

func (s *stubWallets) Delete(_ context.Context, id int) error {
	s.calls = append(s.calls, "delete")
	s.id = id
	return s.err
}

func serve(t *testing.T, store api.Wallets, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	newServer(t, store, api.Config{}).ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding HTTP %d response %q: %v", rec.Code, rec.Body, err)
	}
	return body
}
