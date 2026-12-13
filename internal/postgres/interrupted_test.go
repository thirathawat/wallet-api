//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/thirathawat/wallet-api/internal/api"
)

func TestWalletInterruptedWrite(t *testing.T) {
	const body = `{"userId":8,"userName":"Jo","walletName":"Trip","walletType":"Savings","balance":12.34}`
	const itemPath = "/api/v1/wallets/1"
	dropNow := make(chan struct{})
	close(dropNow)
	for _, test := range []struct {
		name      string
		method    string
		path      string
		body      string
		statement string
		drop      <-chan struct{}
	}{
		{name: "silent server", method: http.MethodDelete, path: itemPath, statement: "DELETE FROM user_wallet"},
		{name: "lost delete response", method: http.MethodDelete, path: itemPath, statement: "DELETE FROM user_wallet", drop: dropNow},
		{name: "lost create response", method: http.MethodPost, path: "/api/v1/wallets", body: body, statement: "INSERT INTO user_wallet", drop: dropNow},
		{name: "lost update response", method: http.MethodPut, path: itemPath, body: body, statement: "UPDATE user_wallet", drop: dropNow},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listening on loopback for %s: %v", test.name, err)
			}
			setDatabaseEnv(t)
			t.Setenv("POSTGRES_PORT", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))

			var workers sync.WaitGroup
			var writes int
			done := make(chan struct{})
			workers.Go(func() {
				for {
					conn, err := listener.Accept()
					if errors.Is(err, net.ErrClosed) {
						return
					}
					if err != nil {
						t.Errorf("accepting database connection: %v", err)
						return
					}
					executed, err := receiveWrite(conn, test.statement)
					if err != nil {
						t.Errorf("receiving %s for %s: %v", test.method, test.name, err)
					}
					if executed {
						writes++
						select {
						case <-test.drop:
						case <-done:
						case <-time.After(time.Second):
							t.Errorf("%s %s remained blocked after a second (%s)", test.method, test.path, test.name)
						}
					}
					if err := conn.Close(); err != nil {
						t.Errorf("closing database connection: %v", err)
					}
				}
			})
			defer func() {
				close(done)
				if err := listener.Close(); err != nil {
					t.Errorf("closing database listener: %v", err)
				}
				workers.Wait()
				if writes != 1 {
					t.Errorf("%s executions after %s = %d, want 1", test.statement, test.name, writes)
				}
			}()

			db, err := Open(t.Context(), "")
			if err != nil {
				t.Fatalf("opening loopback database: %v", err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Errorf("closing loopback pool: %v", err)
				}
			})
			server, err := api.New(Wallets{DB: db}, api.Config{})
			if err != nil {
				t.Fatalf("creating API for %s: %v", test.name, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, test.method, test.path, strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s %s after %s returned %d, want 503", test.method, req.URL, test.name, rec.Code)
			}
		})
	}
}

// receiveWrite completes startup and pings, then stops after receiving the
// write. A cancellation on a second socket does not answer the pending query.
func receiveWrite(conn net.Conn, statement string) (bool, error) {
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return false, err
	}
	backend := pgproto3.NewBackend(conn, conn)
	startup, err := backend.ReceiveStartupMessage()
	if err != nil {
		return false, err
	}
	if _, ok := startup.(*pgproto3.CancelRequest); ok {
		return false, nil
	}
	backend.Send(&pgproto3.AuthenticationOk{})
	backend.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{1, 2, 3, 4}})
	ready := &pgproto3.ReadyForQuery{TxStatus: 'I'}
	backend.Send(ready)
	if err := backend.Flush(); err != nil {
		return false, err
	}
	var executed bool
	for {
		message, err := backend.Receive()
		if err != nil {
			return false, err
		}
		switch msg := message.(type) {
		case *pgproto3.Query:
			backend.Send(&pgproto3.EmptyQueryResponse{})
			backend.Send(ready)
		case *pgproto3.Parse:
			if !strings.HasPrefix(strings.TrimSpace(msg.Query), statement) {
				return false, fmt.Errorf("unexpected SQL %q", msg.Query)
			}
			backend.Send(&pgproto3.ParseComplete{})
		case *pgproto3.Execute:
			executed = true
		case *pgproto3.Sync:
			if executed {
				return true, nil
			}
			backend.Send(ready)
		}
		if err := backend.Flush(); err != nil {
			return false, err
		}
	}
}
