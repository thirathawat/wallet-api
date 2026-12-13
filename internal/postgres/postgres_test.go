package postgres

import (
	"crypto/tls"
	"crypto/x509"
	"database/sql/driver"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/thirathawat/wallet-api/internal/wallet"
)

func TestReadConfigPort(t *testing.T) {
	setDatabaseEnv(t)

	for _, port := range []string{"5432", "+5432", "0x1538"} {
		t.Setenv("POSTGRES_PORT", port)
		cfg, err := readConfig("")
		if err != nil {
			t.Errorf("readConfig with POSTGRES_PORT=%q: %v", port, err)
			continue
		}
		if cfg.Port != 5432 {
			t.Errorf("readConfig with POSTGRES_PORT=%q returned port %d, want 5432", port, cfg.Port)
		}
	}
}

func TestReadConfigInvalidPort(t *testing.T) {
	setDatabaseEnv(t)

	for _, port := range []string{"false", "-1", "0", "65536"} {
		t.Setenv("POSTGRES_PORT", port)
		if _, err := readConfig(""); err == nil || !strings.Contains(err.Error(), "POSTGRES_PORT") {
			t.Errorf("readConfig with POSTGRES_PORT=%q returned %v, want error identifying POSTGRES_PORT", port, err)
		}
	}
}

func TestReadConfigSession(t *testing.T) {
	setDatabaseEnv(t)
	t.Setenv("PGOPTIONS", "-c search_path=other")
	t.Setenv("PGTZ", "Asia/Bangkok")
	t.Setenv("PGAPPNAME", "unrelated")
	t.Setenv("POSTGRES_PASSWORD", "a + b\\c'd?&")
	cfg, err := readConfig("")
	if err != nil {
		t.Fatalf("readConfig with a valid environment: %v", err)
	}
	want := map[string]string{"client_encoding": "UTF8", "datestyle": "ISO, MDY", "timezone": "UTC"}
	if diff := cmp.Diff(want, cfg.RuntimeParams); diff != "" {
		t.Errorf("readConfig session (-want +got)\n%s", diff)
	}
	if cfg.Password != "a + b\\c'd?&" {
		t.Error("readConfig changed special characters in the database password")
	}
}

func TestReadConfigEmptySetting(t *testing.T) {
	for _, key := range []string{"POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB_NAME"} {
		t.Run(key, func(t *testing.T) {
			setDatabaseEnv(t)
			t.Setenv(key, "")
			if _, err := readConfig(""); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("readConfig with empty %s returned %v, want error identifying %s", key, err, key)
			}
		})
	}
}

func TestReadConfigDestination(t *testing.T) {
	setDatabaseEnv(t)
	t.Setenv("PGHOSTADDR", "127.0.0.2")
	t.Setenv("PGHOST", "other,backup")
	t.Setenv("PGPORT", "invalid")
	t.Setenv("PGUSER", "unrelated")
	t.Setenv("PGPASSWORD", "other")
	t.Setenv("PGCONNECT_TIMEOUT", "invalid")
	t.Setenv("PGSSLMODE", "verify-full")
	t.Setenv("PGSSLROOTCERT", "missing")
	t.Setenv("PGSSLCERTMODE", "invalid")
	t.Setenv("PGTARGETSESSIONATTRS", "read-only")
	t.Setenv("PGCHANNELBINDING", "invalid")
	t.Setenv("PGREQUIREAUTH", "invalid")
	t.Setenv("PGMINPROTOCOLVERSION", "invalid")
	t.Setenv("PGMAXPROTOCOLVERSION", "invalid")
	t.Setenv("PGDATABASE", "elsewhere")

	cfg, err := readConfig("")
	if err != nil {
		t.Fatalf("readConfig with unrelated PostgreSQL settings: %v", err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 5432 || cfg.Database != "wallet" {
		t.Errorf("readConfig destination = %s:%d/%s, want 127.0.0.1:5432/wallet", cfg.Host, cfg.Port, cfg.Database)
	}
	if len(cfg.Fallbacks) != 0 || cfg.TLSConfig != nil || cfg.ValidateConnect != nil {
		t.Error("readConfig allowed ambient PostgreSQL settings to change the destination or transport")
	}
	if cfg.User != "test" || cfg.Password != "local" {
		t.Error("readConfig changed the configured PostgreSQL credentials")
	}
}

func TestReadConfigTLS(t *testing.T) {
	setDatabaseEnv(t)
	t.Setenv("POSTGRES_HOST", "db.internal")
	t.Setenv("PGSSLMODE", "disable")
	t.Setenv("PGSSLSNI", "0")
	t.Setenv("PGSSLNEGOTIATION", "direct")
	t.Setenv("PGSSLCERT", "missing")
	t.Setenv("PGSSLKEY", "missing")
	site := httptest.NewTLSServer(http.NotFoundHandler())
	defer site.Close()
	cert := site.Certificate()
	path := filepath.Join(t.TempDir(), "root + cert.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatalf("writing test CA: %v", err)
	}
	cfg, err := readConfig(path)
	if err != nil {
		t.Fatalf("readConfig with a trusted root: %v", err)
	}
	secure := cfg.TLSConfig
	if secure == nil || secure.RootCAs == nil {
		t.Fatal("readConfig with a database CA did not initialize TLS trust")
	}
	if secure.InsecureSkipVerify || secure.ServerName != "db.internal" || secure.MinVersion != tls.VersionTLS12 || len(cfg.Fallbacks) != 0 {
		t.Error("readConfig with a database CA must verify the certificate chain and hostname over TLS 1.2 or later")
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: secure.RootCAs}); err != nil {
		t.Errorf("readConfig with a trusted root did not load the configured CA: %v", err)
	}
}

func TestReadConfigSystemTLS(t *testing.T) {
	setDatabaseEnv(t)
	cfg, err := readConfig("system")
	if err != nil {
		t.Fatalf("readConfig with system roots: %v", err)
	}
	if cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != "127.0.0.1" || cfg.TLSConfig.MinVersion != tls.VersionTLS12 || len(cfg.Fallbacks) != 0 {
		t.Error("readConfig with system roots must require verified TLS for the configured IP")
	}
}

func TestReadConfigRejectsUnverifiedTLS(t *testing.T) {
	setDatabaseEnv(t)
	if _, err := readConfig(filepath.Join(t.TempDir(), "missing.crt")); err == nil {
		t.Error("readConfig succeeded with a missing database CA")
	}
	t.Setenv("POSTGRES_HOST", "/tmp")
	if _, err := readConfig("system"); err == nil {
		t.Error("readConfig allowed a Unix socket to bypass required TLS")
	}
}

func TestReadConfigRejectsService(t *testing.T) {
	setDatabaseEnv(t)
	t.Setenv("PGSERVICE", "unrelated")
	if _, err := readConfig(""); err == nil || !strings.Contains(err.Error(), "PGSERVICE") {
		t.Errorf("readConfig with PGSERVICE = %v, want error identifying PGSERVICE", err)
	}
}

func TestReadConfigRejectsMultipleHosts(t *testing.T) {
	setDatabaseEnv(t)
	t.Setenv("POSTGRES_HOST", "localhost,other")
	if _, err := readConfig(""); err == nil || !strings.Contains(err.Error(), "POSTGRES_HOST") {
		t.Errorf("readConfig with multiple hosts = %v, want error identifying POSTGRES_HOST", err)
	}
}

func TestMapQueryErrorUnavailable(t *testing.T) {
	for _, cause := range []error{
		&pgconn.PgError{Code: "55P03"},
		&pgconn.PgError{Code: "08006"},
		&pgconn.PgError{Code: "53300"},
		&pgconn.PgError{Code: "57P01"},
		&pgconn.PgError{Code: "57P02"},
		&pgconn.PgError{Code: "57P03"},
		&pgconn.PgError{Code: "57P05"},
		os.ErrDeadlineExceeded,
		io.EOF,
		io.ErrUnexpectedEOF,
		driver.ErrBadConn,
		pgconn.ErrConnClosed,
		&net.OpError{Op: "read", Net: "tcp", Err: net.ErrClosed},
	} {
		err := mapQueryError(fmt.Errorf("database: %w", cause))
		if !errors.Is(err, wallet.ErrUnavailable) || !errors.Is(err, cause) {
			t.Errorf("mapQueryError(%v) = %v, want ErrUnavailable with the underlying cause", cause, err)
		}
	}
}

func setDatabaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PGSERVICE", "")
	t.Setenv("POSTGRES_HOST", "127.0.0.1")
	t.Setenv("POSTGRES_PORT", "5432")
	t.Setenv("POSTGRES_USER", "test")
	t.Setenv("POSTGRES_PASSWORD", "local")
	t.Setenv("POSTGRES_DB_NAME", "wallet")
}
