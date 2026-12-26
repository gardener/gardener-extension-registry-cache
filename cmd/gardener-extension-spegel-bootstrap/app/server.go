// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/go-logr/logr"
)

type server struct {
	peers  *http.Server
	health *http.Server
	log    logr.Logger
}

func newServer(o *Options, nodes nodeLister, log logr.Logger) (*server, error) {
	tlsConfig, err := loadTLSConfig(o.TLSCertFile, o.TLSKeyFile, o.ClientCAFile)
	if err != nil {
		return nil, err
	}
	peersMux := http.NewServeMux()
	peersMux.Handle("GET /bootstrap-nodes", &peerHandler{nodes: nodes, limit: o.Limit, log: log})
	healthMux := http.NewServeMux()
	healthMux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
			log.Error(err, "Failed to write health response")
		}
	})
	newHTTPServer := func(address string, handler http.Handler) *http.Server {
		return &http.Server{
			Addr:              address,
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
			ErrorLog:          slog.NewLogLogger(logr.ToSlogHandler(log), slog.LevelError),
		}
	}
	peers := newHTTPServer(o.PeersBindAddress, peersMux)
	peers.TLSConfig = tlsConfig
	return &server{peers: peers, health: newHTTPServer(o.HealthBindAddress, healthMux), log: log}, nil
}

func loadTLSConfig(certFile, keyFile, caFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load server TLS certificate and key: %w", err)
	}
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read client CA bundle: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("client CA bundle contains no certificates")
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}, nil
}

func (s *server) run(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	// Bind both listeners before serving, so a bind failure cannot leave a
	// partially started bootstrap server running.
	listenConfig := &net.ListenConfig{}
	peersListener, err := listenConfig.Listen(ctx, "tcp", s.peers.Addr)
	if err != nil {
		return fmt.Errorf("listen for bootstrap peers: %w", err)
	}
	defer peersListener.Close()
	healthListener, err := listenConfig.Listen(ctx, "tcp", s.health.Addr)
	if err != nil {
		return fmt.Errorf("listen for health checks: %w", err)
	}
	defer healthListener.Close()
	return s.serve(ctx, peersListener, healthListener)
}

func (s *server) serve(ctx context.Context, peersListener, healthListener net.Listener) error {
	for _, srv := range []*http.Server{s.peers, s.health} {
		srv.BaseContext = func(net.Listener) context.Context { return ctx }
	}

	results := make(chan error, 2)
	serve := func(name string, run func() error) {
		err := run()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		if err != nil {
			err = fmt.Errorf("serve %s: %w", name, err)
		}
		results <- err
	}
	s.log.Info("Serving bootstrap peers and health checks", "peersAddress", peersListener.Addr().String(), "healthAddress", healthListener.Addr().String())
	go serve("bootstrap peers", func() error { return s.peers.ServeTLS(peersListener, "", "") })
	go serve("health checks", func() error { return s.health.Serve(healthListener) })

	var errs []error
	remaining := 2
	select {
	case <-ctx.Done():
	case err := <-results:
		errs = append(errs, err)
		remaining--
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, srv := range []*http.Server{s.peers, s.health} {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			errs = append(errs, fmt.Errorf("shut down server at %s: %w", srv.Addr, err))
			if err := srv.Close(); err != nil {
				errs = append(errs, fmt.Errorf("close server at %s: %w", srv.Addr, err))
			}
		}
	}
	for range remaining {
		errs = append(errs, <-results)
	}
	return errors.Join(errs...)
}
