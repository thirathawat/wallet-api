package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServeDrainsActiveRequest(t *testing.T) {
	site := httptest.NewTLSServer(http.NotFoundHandler())
	defer site.Close()
	client := site.Client()
	client.Timeout = 5 * time.Second

	tests := []struct {
		scheme string
		cfg    Config
	}{
		{scheme: "http"},
		{scheme: "https", cfg: writeKeyPair(t, site.TLS.Certificates[0])},
	}
	for _, test := range tests {
		t.Run(test.scheme, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				srv := r.Context().Value(http.ServerContextKey).(*http.Server)
				if srv.ReadHeaderTimeout != 5*time.Second || srv.ReadTimeout != 10*time.Second || srv.WriteTimeout != 15*time.Second || srv.IdleTimeout != time.Minute {
					t.Errorf("cfg.serve(%s) timeouts (header, read, write, idle) = (%v, %v, %v, %v), want (5s, 10s, 15s, 1m)", test.scheme, srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout)
				}
				if r.TLS != nil && srv.TLSConfig.MinVersion != tls.VersionTLS12 {
					t.Errorf("cfg.serve(%s) minimum TLS version = %v, want TLS 1.2", test.scheme, srv.TLSConfig.MinVersion)
				}

				draining := make(chan struct{})
				srv.RegisterOnShutdown(func() { close(draining) })
				cancel()
				select {
				case <-draining:
					w.WriteHeader(http.StatusNoContent)
				case <-r.Context().Done():
					t.Errorf("cfg.serve(%s) canceled the request before shutdown began", test.scheme)
				}
			})

			done := make(chan error, 1)
			go func() { done <- test.cfg.serve(ctx, listener, handler) }()
			resp, err := client.Get(test.scheme + "://" + listener.Addr().String())
			if err != nil {
				t.Fatalf("cfg.serve(%s) GET / during shutdown: %v", test.scheme, err)
			}
			if err := resp.Body.Close(); err != nil {
				t.Errorf("cfg.serve(%s) closing GET / response: %v", test.scheme, err)
			}
			if resp.StatusCode != http.StatusNoContent {
				t.Errorf("cfg.serve(%s) GET / during shutdown status = %d, want 204", test.scheme, resp.StatusCode)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("cfg.serve(%s) after draining: %v", test.scheme, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("cfg.serve(%s) did not exit after draining the request", test.scheme)
			}
		})
	}
}

func TestServeCanceledAtStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Serve(ctx, http.NotFoundHandler(), Config{Address: "127.0.0.1:0"}); err != nil {
		t.Errorf("Serve with canceled context: %v", err)
	}
}

func TestServeListenFailure(t *testing.T) {
	site := httptest.NewServer(http.NotFoundHandler())
	defer site.Close()
	cfg := Config{Address: site.Listener.Addr().String()}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := Serve(ctx, http.NotFoundHandler(), cfg)
	if op, ok := errors.AsType[*net.OpError](err); !ok || op.Op != "listen" {
		t.Errorf("Serve(%q) error = %v, want listen failure", cfg.Address, err)
	}
}

func TestServeIncompleteKeyPair(t *testing.T) {
	for _, cfg := range []Config{{CertFile: "missing.crt"}, {KeyFile: "missing.key"}} {
		cfg.Address = "127.0.0.1:0"
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := Serve(ctx, http.NotFoundHandler(), cfg)
		cancel()
		if err == nil || errors.Is(err, os.ErrNotExist) {
			t.Errorf("Serve(%+v) error = %v, want incomplete pair rejected before reading files", cfg, err)
		}
	}
}

func TestServeMissingKeyPair(t *testing.T) {
	cfg := Config{Address: "127.0.0.1:0", CertFile: "missing.crt", KeyFile: "missing.key"}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := Serve(ctx, http.NotFoundHandler(), cfg); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Serve(%+v) error = %v, want missing file", cfg, err)
	}
}

func writeKeyPair(t *testing.T, cert tls.Certificate) Config {
	t.Helper()
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, kind string, der []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return Config{
		CertFile: write("server.crt", "CERTIFICATE", cert.Certificate[0]),
		KeyFile:  write("server.key", "PRIVATE KEY", key),
	}
}
