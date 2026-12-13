package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func TestListPageSize(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  int
	}{
		{name: "default", query: "", want: 50},
		{name: "zero", query: "?pageSize=0", want: 50},
		{name: "one", query: "?pageSize=1", want: 1},
		{name: "maximum", query: "?pageSize=1000", want: 1000},
		{name: "clamped", query: "?pageSize=1001", want: 1000},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := "/api/v1/wallets" + test.query
			stub := &stubWallets{rows: make([]wallet.Wallet, test.want+1)}
			rec := serve(t, stub, http.MethodGet, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", path, rec.Code)
			}
			if got := stub.filter.Limit; got != test.want+1 {
				t.Errorf("GET %s List limit = %d, want %d", path, got, test.want+1)
			}
			page := decodePage(t, rec, path)
			if len(page.Items) != test.want || page.Next == "" || url.QueryEscape(page.Next) != page.Next {
				t.Errorf("GET %s returned %d items and token %q, want %d items and a URL-safe token", path, len(page.Items), page.Next, test.want)
			}
		})
	}
}

func TestListInvalidPagination(t *testing.T) {
	for _, query := range []string{
		"pageSize=-1", "pageSize=private", "pageSize=1.2", "pageSize=", "pageSize=50&pageSize=1",
		"pageToken=private", "pageToken=", "pageToken=%zz", "pageSize=%xx",
	} {
		path := "/api/v1/wallets?" + query
		stub := &stubWallets{}
		rec := serve(t, stub, http.MethodGet, path, "")
		if rec.Code != http.StatusBadRequest || len(stub.calls) != 0 || strings.Contains(rec.Body.String(), "private") {
			t.Errorf("GET %s returned %d %s, store calls = %q, want 400 with a safe error and no call", path, rec.Code, rec.Body, stub.calls)
		}
	}
}

func TestListPageToken(t *testing.T) {
	const path = "/api/v1/users/1/wallets?walletType=Savings"
	first := &stubWallets{rows: []wallet.Wallet{{ID: -4}, {ID: 0}}}
	const initial = path + "&pageSize=1"
	rec := serve(t, first, http.MethodGet, initial, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200", initial, rec.Code)
	}
	token := decodePage(t, rec, initial).Next
	if token == "" {
		t.Fatalf("GET %s first page missing nextPageToken in %s", initial, rec.Body)
	}

	t.Run("next page", func(t *testing.T) {
		second := &stubWallets{rows: []wallet.Wallet{{ID: 0}, {ID: 9}}}
		next := "/api/v1/users/1/wallets?wallet_type=Savings&pageSize=2&pageToken=" + token
		rec := serve(t, second, http.MethodGet, next, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", next, rec.Code)
		}
		page := decodePage(t, rec, next)
		if page.Next != "" {
			t.Errorf("GET %s returned nextPageToken on a full final page", next)
		}
		if got := len(page.Items); got != 2 {
			t.Errorf("GET %s item count = %d, want 2", next, got)
		}
		want := wallet.Filter{UserID: "1", Type: "Savings", AfterID: new(-4), Limit: 3}
		if diff := cmp.Diff(want, second.filter); diff != "" {
			t.Errorf("GET %s List filter (-want +got)\n%s", next, diff)
		}
	})

	for _, invalid := range []string{
		"/api/v1/users/2/wallets?walletType=Savings&pageToken=" + token,
		"/api/v1/users/1/wallets?walletType=Credit+Card&pageToken=" + token,
		"/api/v1/wallets?walletType=Savings&pageToken=" + token,
		path + "&pageToken=" + token + "&pageToken=" + token,
		path + "&pageToken=" + token[1:],
		path + "&pageToken=" + token[1:] + token[:1],
	} {
		stub := &stubWallets{}
		rec := serve(t, stub, http.MethodGet, invalid, "")
		if rec.Code != http.StatusBadRequest || len(stub.calls) != 0 {
			t.Errorf("GET %s status = %d, store calls = %q, want 400 without a call", invalid, rec.Code, stub.calls)
		}
	}
}

type listPage struct {
	Next  string          `json:"nextPageToken"`
	Items []wallet.Wallet `json:"items"`
}

func decodePage(t *testing.T, rec *httptest.ResponseRecorder, path string) listPage {
	t.Helper()
	var result struct {
		Data listPage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decoding GET %s page: %v", path, err)
	}
	return result.Data
}

func TestPublishedPageSizes(t *testing.T) {
	rec := serve(t, &stubWallets{}, http.MethodGet, "/swagger/doc.json", "")
	var doc struct {
		Components struct {
			Parameters struct {
				PageSize struct {
					Schema struct {
						Default     int
						MaxPageSize int `json:"x-maxPageSize"`
					}
				}
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decoding the published pageSize schema: %v", err)
	}

	schema := doc.Components.Parameters.PageSize.Schema
	for _, test := range []struct {
		path string
		want int
	}{
		{path: "/api/v1/wallets", want: schema.Default},
		{path: "/api/v1/wallets?pageSize=2147483647", want: schema.MaxPageSize},
	} {
		stub := &stubWallets{}
		rec := serve(t, stub, http.MethodGet, test.path, "")
		if rec.Code != http.StatusOK || stub.filter.Limit-1 != test.want {
			t.Errorf("GET %s status and page size = (%d, %d), want 200 and OpenAPI size %d", test.path, rec.Code, stub.filter.Limit-1, test.want)
		}
	}
}
