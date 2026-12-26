package api_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/thirathawat/wallet-api/internal/api"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

const walletBody = `{"id":999,"userId":8,"userName":"Jo","walletName":"Daily","walletType":"Credit Card","balance":-9.325}`

func TestCreate(t *testing.T) {
	stub := &stubWallets{}
	rec := serve(t, stub, http.MethodPost, "/api/v1/wallets", walletBody)
	want := wallet.Wallet{UserID: 8, UserName: "Jo", Name: "Daily", Type: "Credit Card", Balance: "-9.325"}
	if diff := cmp.Diff(want, stub.item); diff != "" {
		t.Errorf("Create input for POST wallets (-want +got)\n%s", diff)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST wallets status = %d, want 201, body %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Location"); got != "/api/v1/wallets/7" {
		t.Errorf("POST wallets Location = %q, want /api/v1/wallets/7", got)
	}
	if diff := cmp.Diff(walletResponse(), decodeBody(t, rec)); diff != "" {
		t.Errorf("POST wallets response (-want +got)\n%s", diff)
	}
}

func TestFetch(t *testing.T) {
	stub := &stubWallets{item: storedWallet()}
	rec := serve(t, stub, http.MethodGet, "/api/v1/wallets/7", "")
	if rec.Code != http.StatusOK || stub.id != 7 {
		t.Errorf("GET wallet 7 = (status %d, ID %d), want (200, 7)", rec.Code, stub.id)
	}
	if diff := cmp.Diff(walletResponse(), decodeBody(t, rec)); diff != "" {
		t.Errorf("GET wallet 7 response (-want +got)\n%s", diff)
	}
}

func TestReplace(t *testing.T) {
	stub := &stubWallets{}
	rec := serve(t, stub, http.MethodPut, "/api/v1/wallets/7", walletBody)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("PUT wallet 7 = (%d, %q), want (204, empty body)", rec.Code, rec.Body)
	}
	want := wallet.Wallet{ID: 7, UserID: 8, UserName: "Jo", Name: "Daily", Type: "Credit Card", Balance: "-9.325"}
	if diff := cmp.Diff(want, stub.item); diff != "" {
		t.Errorf("Update input for PUT wallet 7 (-want +got)\n%s", diff)
	}
}

func TestDelete(t *testing.T) {
	stub := &stubWallets{}
	rec := serve(t, stub, http.MethodDelete, "/api/v1/wallets/7", "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("DELETE wallet 7 = (%d, %q), want (204, empty body)", rec.Code, rec.Body)
	}
	if !cmp.Equal(stub.calls, []string{"delete"}) || stub.id != 7 {
		t.Errorf("DELETE wallet 7 called %q with ID %d, want delete with ID 7", stub.calls, stub.id)
	}
}

func TestInvalidInputSkipsStore(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "missing wallet fields", method: http.MethodPost, path: "/api/v1/wallets", body: "{}"},
		{name: "truncated JSON", method: http.MethodPut, path: "/api/v1/wallets/7", body: "{"},
		{name: "replace with nonnumeric ID", method: http.MethodPut, path: "/api/v1/wallets/x", body: walletBody},
		{name: "delete with nonnumeric ID", method: http.MethodDelete, path: "/api/v1/wallets/x"},
		{name: "fetch with nonnumeric ID", method: http.MethodGet, path: "/api/v1/wallets/x"},
		{name: "fetch with ID above int32 range", method: http.MethodGet, path: "/api/v1/wallets/2147483648"},
	}
	for _, test := range tests {
		stub := &stubWallets{}
		rec := serve(t, stub, test.method, test.path, test.body)
		if rec.Code != http.StatusBadRequest || len(stub.calls) != 0 {
			t.Errorf("ServeHTTP(%s %s) for %s returned status %d and store calls %q, want 400 without a call", test.method, test.path, test.name, rec.Code, stub.calls)
		}
	}
}

func TestStoreFailure(t *testing.T) {
	missing := fmt.Errorf("lookup: %w", wallet.ErrNotFound)
	failed := errors.New("private database diagnostic")
	tests := []struct {
		method string
		path   string
		err    error
		want   int
	}{
		{method: http.MethodGet, path: "/api/v1/wallets/7", err: missing, want: 404},
		{method: http.MethodPut, path: "/api/v1/wallets/7", err: missing, want: 404},
		{method: http.MethodDelete, path: "/api/v1/wallets/7", err: missing, want: 404},
		{method: http.MethodGet, path: "/api/v1/wallets/7", err: failed, want: 500},
		{method: http.MethodPost, path: "/api/v1/wallets", err: failed, want: 500},
		{method: http.MethodPut, path: "/api/v1/wallets/7", err: failed, want: 500},
		{method: http.MethodDelete, path: "/api/v1/wallets/7", err: failed, want: 500},
	}
	for _, test := range tests {
		rec := serve(t, &stubWallets{err: test.err}, test.method, test.path, walletBody)
		if rec.Code != test.want {
			t.Errorf("%s %s with %v status = %d, want %d", test.method, test.path, test.err, rec.Code, test.want)
		}
	}
}

func TestWriteMediaParameters(t *testing.T) {
	tests := []struct {
		contentType string
		want        int
		calls       []string
	}{
		{contentType: "application/json;;", want: 201, calls: []string{"create"}},
		{contentType: "application/json; ;charset=utf-8", want: 201, calls: []string{"create"}},
		{contentType: `application/json; charset="UTF-8"; ;`, want: 201, calls: []string{"create"}},
		{contentType: "application/json; charset=latin1; charset*=UTF-8''utf-8", want: 415},
		{contentType: "application/json; charset*=utf-8''utf-8", want: 415},
		{contentType: "application/json; format*=unknown''value", want: 415},
		{contentType: "application/json; charset=utf-8; charset=utf-8", want: 415},
		{contentType: "application/json; charset = utf-8", want: 415},
		{contentType: "application/json, text/plain", want: 415},
	}
	for _, test := range tests {
		stub := &stubWallets{}
		server := newServer(t, stub, api.Config{})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/wallets", strings.NewReader(walletBody))
		req.Header.Set("Content-Type", test.contentType)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != test.want {
			t.Errorf("POST %s with Content-Type %q returned %d, want %d", req.URL, test.contentType, rec.Code, test.want)
		}
		if diff := cmp.Diff(test.calls, stub.calls); diff != "" {
			t.Errorf("POST %s with Content-Type %q store calls (-want +got)\n%s", req.URL, test.contentType, diff)
		}
	}
}

func storedWallet() wallet.Wallet {
	return wallet.Wallet{
		ID:        7,
		UserID:    8,
		UserName:  "Jo",
		Name:      "Daily",
		Type:      "Credit Card",
		Balance:   "-9.325",
		CreatedAt: time.Date(2024, time.March, 25, 14, 19, 0, 0, time.UTC),
	}
}

func walletResponse() map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"data": map[string]any{
			"id": "7", "userId": 8.0, "userName": "Jo", "walletName": "Daily",
			"walletType": "Credit Card", "balance": -9.325, "createdAt": "2024-03-25T14:19:00Z",
		},
	}
}
