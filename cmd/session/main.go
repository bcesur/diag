// Command session runs the session service: cars on CAR_ADDR over mTLS, technicians on TECH_ADDR.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/bcesur/diag/internal/auth"
	"github.com/bcesur/diag/internal/session"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	fail := func(msg string, args ...any) {
		log.Error(msg, args...)
		os.Exit(1)
	}
	carAddr, techAddr, dir := env("CAR_ADDR", ":8443"), env("TECH_ADDR", ":8444"), env("CERT_DIR", "certs")
	issuer, clientID := os.Getenv("COGNITO_ISSUER"), os.Getenv("COGNITO_CLIENT_ID")
	if issuer == "" || clientID == "" {
		fail("COGNITO_ISSUER and COGNITO_CLIENT_ID are required")
	}

	verifier, err := auth.NewVerifier(context.Background(), issuer, clientID)
	if err != nil {
		fail("verifier", "err", err)
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.pem"), filepath.Join(dir, "server-key.pem"))
	if err != nil {
		fail("server certificate", "err", err)
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		fail("CA certificate", "err", err)
	}
	cas := x509.NewCertPool()
	if !cas.AppendCertsFromPEM(caPEM) {
		fail("CA certificate: no PEM certificate in ca.pem")
	}

	cfg := session.DefaultConfig()
	cfg.Verifier, cfg.Log = verifier, log
	s := session.NewServer(cfg)

	carMux := http.NewServeMux()
	carMux.Handle("/car", s.CarHandler())
	carLn, err := tls.Listen("tcp", carAddr, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    cas,
	})
	if err != nil {
		fail("listen car", "err", err)
	}
	techMux := http.NewServeMux()
	techMux.Handle("/tech", s.TechHandler())
	techLn, err := tls.Listen("tcp", techAddr, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	})
	if err != nil {
		fail("listen tech", "err", err)
	}

	log.Info("listening", "car", carAddr, "tech", techAddr)
	errs := make(chan error, 2)
	// ReadHeaderTimeout also bounds the TLS handshake; no Read/WriteTimeout, so upgraded WebSockets stay open
	go func() { errs <- (&http.Server{Handler: carMux, ReadHeaderTimeout: 10 * time.Second}).Serve(carLn) }()
	go func() { errs <- (&http.Server{Handler: techMux, ReadHeaderTimeout: 10 * time.Second}).Serve(techLn) }()
	fail("serve", "err", <-errs)
}
