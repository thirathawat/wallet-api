// Package server runs the wallet API over HTTP or HTTPS.
package server

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"
)

// Config specifies a listen address and an optional TLS certificate and key pair.
type Config struct {
	Address  string
	CertFile string
	KeyFile  string
}

// Serve runs handler until ctx is canceled or serving fails. On cancellation it
// gives active requests up to 15 seconds to finish before closing connections.
func Serve(ctx context.Context, handler http.Handler, cfg Config) error {
	if (cfg.CertFile == "") != (cfg.KeyFile == "") {
		return errors.New("TLS certificate and key files must be supplied together")
	}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", cfg.Address)
	if err != nil {
		return err
	}
	err = cfg.serve(ctx, listener, handler)
	// ServeTLS leaves the listener open if it cannot load the key pair.
	if closeErr := listener.Close(); !errors.Is(closeErr, net.ErrClosed) {
		return errors.Join(err, closeErr)
	}
	return err
}

func (cfg Config) serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       time.Minute,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
	}

	var shutdownErr error
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		const gracePeriod = 15 * time.Second
		drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), gracePeriod)
		defer cancel()
		shutdownErr = srv.Shutdown(drain)
	})

	var err error
	if cfg.CertFile == "" {
		err = srv.Serve(listener)
	} else {
		err = srv.ServeTLS(listener, cfg.CertFile, cfg.KeyFile)
	}
	// Serve returns as soon as Shutdown closes the listener.
	if !stop() {
		<-stopped
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, shutdownErr, srv.Close())
}
