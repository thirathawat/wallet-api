// Command wallet-api serves wallets over local HTTP or authenticated HTTPS.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/caarlos0/env/v11"
	"github.com/thirathawat/wallet-api/internal/api"
	"github.com/thirathawat/wallet-api/internal/postgres"
	"github.com/thirathawat/wallet-api/internal/server"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		slog.Error("wallet API stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := readSettings()
	if err != nil {
		return err
	}

	db, err := postgres.Open(ctx, cfg.rootCert)
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	handler, err := api.New(postgres.Wallets{DB: db}, cfg.api)
	if err != nil {
		return errors.Join(err, db.Close())
	}

	slog.Info("starting wallet API", "address", cfg.http.Address, "production", cfg.api.Production)
	err = server.Serve(ctx, handler, cfg.http)
	return errors.Join(err, db.Close())
}

type settings struct {
	api      api.Config
	http     server.Config
	rootCert string
}

func readSettings() (settings, error) {
	mode, present := os.LookupEnv("APP_ENV")
	if !present {
		mode = "local"
	}
	address := cmp.Or(os.Getenv("HTTP_ADDR"), "127.0.0.1:1323")

	switch mode {
	case "local":
		return settings{http: server.Config{Address: address}}, nil
	case "production":
		var secure struct {
			BearerToken string `env:"API_BEARER_TOKEN,required,notEmpty"`
			CertFile    string `env:"TLS_CERT_FILE,required,notEmpty"`
			KeyFile     string `env:"TLS_KEY_FILE,required,notEmpty"`
			RootCert    string `env:"POSTGRES_SSL_ROOT_CERT" envDefault:"system"`
		}
		if err := env.Parse(&secure); err != nil {
			return settings{}, err
		}
		return settings{
			api:      api.Config{Production: true, BearerToken: secure.BearerToken},
			http:     server.Config{Address: address, CertFile: secure.CertFile, KeyFile: secure.KeyFile},
			rootCert: secure.RootCert,
		}, nil
	default:
		return settings{}, errors.New("APP_ENV must be local or production")
	}
}
