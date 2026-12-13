package main

import (
	"os"
	"strings"
	"testing"

	"github.com/thirathawat/wallet-api/internal/api"
	"github.com/thirathawat/wallet-api/internal/server"
)

func TestLocalSettings(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	if err := os.Unsetenv("APP_ENV"); err != nil {
		t.Fatalf("unsetting APP_ENV: %v", err)
	}
	t.Setenv("HTTP_ADDR", "")
	cfg, err := readSettings()
	if err != nil {
		t.Fatalf("readSettings with local defaults: %v", err)
	}
	want := settings{http: server.Config{Address: "127.0.0.1:1323"}}
	if cfg != want {
		t.Error("readSettings in local mode must select local loopback HTTP and the local database")
	}
}

func TestProductionSettings(t *testing.T) {
	setProductionEnv(t)
	t.Setenv("POSTGRES_SSL_ROOT_CERT", "")
	cfg, err := readSettings()
	if err != nil {
		t.Fatalf("readSettings in production: %v", err)
	}
	want := settings{
		api:      api.Config{Production: true, BearerToken: "example-token"},
		http:     server.Config{Address: ":1323", CertFile: "tls.crt", KeyFile: "tls.key"},
		rootCert: "system",
	}
	if cfg != want {
		t.Error("readSettings did not configure the HTTPS listener, service token and database trust")
	}
}

func TestInvalidSettings(t *testing.T) {
	tests := []struct {
		key   string
		value string
	}{
		{key: "APP_ENV", value: "prodution"},
		{key: "TLS_CERT_FILE"},
		{key: "TLS_KEY_FILE"},
		{key: "API_BEARER_TOKEN"},
	}
	for _, test := range tests {
		t.Run(test.key, func(t *testing.T) {
			setProductionEnv(t)
			t.Setenv(test.key, test.value)
			if _, err := readSettings(); err == nil || !strings.Contains(err.Error(), test.key) {
				t.Errorf("readSettings with invalid %s returned %v, want error naming %s", test.key, err, test.key)
			}
		})
	}
}

func TestEmptyEnvironment(t *testing.T) {
	setProductionEnv(t)
	t.Setenv("APP_ENV", "")
	if _, err := readSettings(); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Errorf("readSettings with blank APP_ENV returned %v, want explicit mode error", err)
	}
}

func setProductionEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "production")
	t.Setenv("HTTP_ADDR", ":1323")
	t.Setenv("TLS_CERT_FILE", "tls.crt")
	t.Setenv("TLS_KEY_FILE", "tls.key")
	t.Setenv("API_BEARER_TOKEN", "example-token")
}
