// Package postgres connects the wallet API to PostgreSQL.
package postgres

import (
	"context"
	"crypto/tls"
	"errors"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

const connectTimeout = 5 * time.Second

// Open reads the five POSTGRES_* settings and checks the connection.
// A CA file or "system" requires verified TLS. Only local development uses
// an empty rootCert. The caller owns the returned pool and must close it.
func Open(ctx context.Context, rootCert string) (*sqlx.DB, error) {
	cfg, err := readConfig(rootCert)
	if err != nil {
		return nil, err
	}
	db := openPool(cfg)

	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func readConfig(rootCert string) (*pgx.ConnConfig, error) {
	var db struct {
		Host     string `env:"POSTGRES_HOST,required,notEmpty"`
		Port     string `env:"POSTGRES_PORT,required,notEmpty"`
		User     string `env:"POSTGRES_USER,required,notEmpty"`
		Password string `env:"POSTGRES_PASSWORD,required,notEmpty"`
		Database string `env:"POSTGRES_DB_NAME,required,notEmpty"`
	}
	if err := env.Parse(&db); err != nil {
		return nil, err
	}

	// Accept signed and base-prefixed port numbers.
	port, err := strconv.ParseInt(db.Port, 0, 64)
	if err != nil || port <= 0 || port > math.MaxUint16 {
		return nil, errors.New("invalid POSTGRES_PORT")
	}

	// pgx reads service files before applying connection options. Reject this
	// extra source of settings instead of silently trusting it.
	if os.Getenv("PGSERVICE") != "" {
		return nil, errors.New("PGSERVICE is not supported with POSTGRES_* settings")
	}
	if strings.Contains(db.Host, ",") {
		return nil, errors.New("POSTGRES_HOST must specify one host")
	}

	// Pin connection options that pgx otherwise inherits from libpq settings.
	// Keep the password out of the connection string and parse errors.
	options := url.Values{
		"host":                 {db.Host},
		"port":                 {strconv.FormatInt(port, 10)},
		"user":                 {db.User},
		"dbname":               {db.Database},
		"passfile":             {""},
		"connect_timeout":      {strconv.Itoa(int(connectTimeout / time.Second))},
		"target_session_attrs": {"any"},
		"min_protocol_version": {"3.0"},
		"max_protocol_version": {"3.0"},
		"require_auth":         {""},
		"channel_binding":      {"prefer"},
		"sslmode":              {"disable"},
		"sslrootcert":          {rootCert},
		"sslcertmode":          {"disable"},
		"sslnegotiation":       {"postgres"},
		"sslsni":               {"1"},
	}
	if rootCert != "" {
		options.Set("sslmode", "verify-full")
	}

	// PostgreSQL URIs treat '+' as a literal plus, including in CA paths.
	cfg, err := pgx.ParseConfig("postgresql:///?" + strings.ReplaceAll(options.Encode(), "+", "%20"))
	if err != nil {
		return nil, err
	}
	if rootCert != "" {
		// pgx ignores sslmode for Unix sockets.
		if cfg.TLSConfig == nil {
			return nil, errors.New("POSTGRES_HOST must support TLS")
		}
		cfg.TLSConfig.MinVersion = tls.VersionTLS12
	}

	cfg.Password = db.Password
	cfg.RuntimeParams = map[string]string{"client_encoding": "UTF8", "datestyle": "ISO, MDY", "timezone": "UTC"}

	// Bind text parameters in one round trip so PostgreSQL owns the casts.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	return cfg, nil
}

func openPool(cfg *pgx.ConnConfig) *sqlx.DB {
	// A wallet query doubles as the liveness check for a reused connection.
	skipPing := stdlib.OptionShouldPing(func(context.Context, stdlib.ShouldPingParams) bool { return false })
	db := sqlx.NewDb(stdlib.OpenDB(*cfg, skipPing), "pgx")
	const maxConnections = 10
	db.SetMaxOpenConns(maxConnections)
	return db
}
