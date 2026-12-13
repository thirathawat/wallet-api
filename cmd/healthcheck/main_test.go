package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckReadiness(t *testing.T) {
	for _, tc := range []struct {
		status         int
		wantDiagnostic string
	}{
		{status: 204},
		{status: 200, wantDiagnostic: "GET /readyz returned 200"},
		{status: 503, wantDiagnostic: "GET /readyz returned 503"},
		{status: 302, wantDiagnostic: "GET /readyz returned 302"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/readyz" {
					t.Errorf("checkReadiness sent %s %s, want GET /readyz", r.Method, r.URL.Path)
					w.WriteHeader(204)
					return
				}
				w.Header().Set("Location", "/healthz")
				w.WriteHeader(tc.status)
			}))
			defer server.Close()

			err := checkReadiness(server.URL)
			var diagnostic string
			if err != nil {
				diagnostic = err.Error()
			}
			wantErr := tc.wantDiagnostic != ""
			if (err != nil) != wantErr || !strings.Contains(diagnostic, tc.wantDiagnostic) {
				t.Errorf("checkReadiness with HTTP %d returned %v, want error %t and diagnostic containing %q", tc.status, err, wantErr, tc.wantDiagnostic)
			}
		})
	}
}

func TestCheckReadinessTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			w.WriteHeader(204)
		}
	}))
	defer server.Close()
	if err := checkReadiness(server.URL); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("checkReadiness on a stalled request returned %v, want deadline exceeded", err)
	}
}
