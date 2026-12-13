//go:build integration

package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v4"
	"github.com/thirathawat/wallet-api/internal/api"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func TestCreateThenFetch(t *testing.T) {
	const token = "test-credential"
	server, err := api.New(Wallets{DB: openTestDB(t)}, api.Config{Production: true, BearerToken: token})
	if err != nil {
		t.Fatalf("creating the authenticated API: %v", err)
	}

	const body = `{"userId":7,"userName":"Jo","walletName":"Travel","walletType":"Savings","balance":9.324999999999999999}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/wallets", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	created := httptest.NewRecorder()
	server.ServeHTTP(created, req)
	const location = "/api/v1/wallets/1"
	if got := created.Header().Get("Location"); got != location {
		t.Errorf("POST %s Location = %q, want %q", req.URL, got, location)
	}

	fetch := httptest.NewRequest(http.MethodGet, location, nil)
	fetch.Header.Set("Authorization", "Bearer "+token)
	saved := httptest.NewRecorder()
	server.ServeHTTP(saved, fetch)
	for _, test := range []struct {
		request *http.Request
		rec     *httptest.ResponseRecorder
		status  int
		balance json.Number
	}{
		{request: req, rec: created, status: 201, balance: "9.324999999999999999"},
		{request: fetch, rec: saved, status: 200, balance: "9.32"},
	} {
		method, path := test.request.Method, test.request.URL
		if test.rec.Code != test.status {
			t.Errorf("%s %s status = %d, want %d, body %s", method, path, test.rec.Code, test.status, test.rec.Body)
			continue
		}
		var result struct {
			Data wallet.Wallet `json:"data"`
		}
		if err := json.Unmarshal(test.rec.Body.Bytes(), &result); err != nil {
			t.Errorf("decoding %s %s: %v", method, path, err)
			continue
		}
		if result.Data.Balance != test.balance {
			t.Errorf("%s %s balance = %s, want %s", method, path, result.Data.Balance, test.balance)
		}
	}
}

func TestWalletTypeContract(t *testing.T) {
	db := openTestDB(t)
	var types []string
	if err := db.SelectContext(t.Context(), &types, "SELECT unnest(enum_range(NULL::wallet_type))::text"); err != nil {
		t.Fatalf("reading PostgreSQL wallet types: %v", err)
	}

	server, err := api.New(Wallets{DB: db}, api.Config{})
	if err != nil {
		t.Fatalf("creating the local API: %v", err)
	}

	spec := httptest.NewRecorder()
	server.ServeHTTP(spec, httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
	var doc struct {
		Components struct {
			Parameters map[string]struct {
				Schema struct{ Enum []string }
			}
		}
	}
	if err := json.Unmarshal(spec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("reading wallet types from GET /swagger/doc.json: %v", err)
	}
	if diff := cmp.Diff(types, doc.Components.Parameters["WalletType"].Schema.Enum); diff != "" {
		t.Errorf("GET /swagger/doc.json WalletType enum (-PostgreSQL +OpenAPI)\n%s", diff)
	}

	for _, kind := range types {
		t.Run(kind, func(t *testing.T) {
			input := map[string]any{"userId": 1, "userName": "Jo", "walletName": "Trip", "walletType": kind, "balance": 1}
			body, err := json.Marshal(input)
			if err != nil {
				t.Fatalf("encoding wallet type %q: %v", kind, err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/wallets", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Errorf("POST %s with walletType %q returned %d, want 201", req.URL, kind, rec.Code)
			}
		})
	}
}

func TestWalletQueryTimeout(t *testing.T) {
	type cause struct {
		Deadline      bool
		DriverTimeout bool
		QueryCanceled bool
		HasCancelCode bool
	}
	tests := []struct {
		name             string
		statementTimeout string
		requestTimeout   time.Duration
		want             cause
	}{
		{name: "request deadline", statementTimeout: "0", requestTimeout: 250 * time.Millisecond, want: cause{Deadline: true, DriverTimeout: true}},
		{name: "statement timeout", statementTimeout: "25ms", requestTimeout: 5 * time.Second, want: cause{QueryCanceled: true, HasCancelCode: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := openTestDB(t)
			const script = `
				CREATE FUNCTION pg_temp.slow_delete() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN
					PERFORM pg_sleep(2);
					RETURN NULL;
				END; $$;
				CREATE TRIGGER slow_delete BEFORE DELETE ON user_wallet
				    FOR EACH STATEMENT EXECUTE FUNCTION pg_temp.slow_delete();`
			if _, err := db.ExecContext(t.Context(), script); err != nil {
				t.Fatalf("setting up slow DELETE: %v", err)
			}
			if _, err := db.ExecContext(t.Context(), "SELECT set_config('statement_timeout', $1, false)", test.statementTimeout); err != nil {
				t.Fatalf("setting statement timeout: %v", err)
			}
			server, err := api.New(Wallets{DB: db}, api.Config{})
			if err != nil {
				t.Fatalf("creating server: %v", err)
			}
			writeError := server.HTTPErrorHandler
			server.HTTPErrorHandler = func(err error, c echo.Context) {
				observed := cause{
					Deadline:      errors.Is(err, context.DeadlineExceeded),
					DriverTimeout: pgconn.Timeout(err),
					QueryCanceled: errors.Is(err, wallet.ErrQueryCanceled),
					HasCancelCode: hasSQLState(err, "57014"),
				}
				if diff := cmp.Diff(test.want, observed); diff != "" {
					t.Errorf("DELETE %s with %s cause (-want +got)\n%s", c.Request().URL, test.name, diff)
				}
				writeError(err, c)
			}
			ctx, cancel := context.WithTimeout(t.Context(), test.requestTimeout)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/api/v1/wallets/1", nil)
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("DELETE %s status = %d, want 503", req.URL, rec.Code)
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decoding DELETE response: %v", err)
			}
			if diff := cmp.Diff(unavailableResponse(), got); diff != "" {
				t.Errorf("DELETE %s body (-want +got)\n%s", req.URL, diff)
			}
		})
	}
}

func TestCanceledWalletRequest(t *testing.T) {
	server, err := api.New(Wallets{DB: openTestDB(t)}, api.Config{})
	if err != nil {
		t.Fatalf("creating server: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/wallets", nil)
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET %s canceled before database access returned %d, want 503", req.URL, rec.Code)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decoding canceled GET %s response: %v", req.URL, err)
	}
	if diff := cmp.Diff(unavailableResponse(), got); diff != "" {
		t.Errorf("canceled GET %s response (-want +got)\n%s", req.URL, diff)
	}
}

func unavailableResponse() map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"error":      map[string]any{"code": 503.0, "message": "Service temporarily unavailable."},
	}
}
