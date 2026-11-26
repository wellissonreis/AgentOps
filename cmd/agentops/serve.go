package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"agentops/internal/config"
	httpapi "agentops/internal/http"
	"agentops/internal/metrics/alerts"
)

const serveUsage = "usage: agentops serve [--config FILE] [--db FILE] [--addr 127.0.0.1:8787] [--web web/dist] [--alerts FILE]"

// loopback accepts only addresses of this machine: the dashboard has no remote
// access.
func loopback(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || (host != "127.0.0.1" && host != "::1") {
		return "", fmt.Errorf("address %q is not 127.0.0.1, localhost or ::1: remote access is disabled", addr)
	}
	return net.JoinHostPort(host, port), nil
}

// readOnly opens the database without creating, migrating or writing it. One
// connection, so that PRAGMA data_version detects changes.
func readOnly(ctx context.Context, path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{
		"mode": {"ro"}, "_pragma": {"busy_timeout(5000)", "query_only(1)", "temp_store(2)"}}.Encode()}
	// The driver is registered by internal/store.
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&n); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func runServe(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("serve", flag.ContinueOnError)
	fl.SetOutput(stderr)
	cfgPath := fl.String("config", "", "configuration file")
	dbPath := fl.String("db", "", "database file")
	addr := fl.String("addr", "127.0.0.1:8787", "loopback address")
	web := fl.String("web", "web/dist", "built dashboard directory")
	alertsPath := fl.String("alerts", "", "alert thresholds file (JSON); empty uses the defaults")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	if fl.NArg() > 0 {
		fmt.Fprintln(stderr, serveUsage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintln(stderr, "error: serve:", err)
		return 1
	}
	listenOn, err := loopback(*addr)
	if err != nil {
		return failed(err)
	}
	if *cfgPath == "" {
		if *cfgPath, err = config.DefaultPath(); err != nil {
			return failed(err)
		}
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return failed(fmt.Errorf("config: %w", err))
	}
	if *dbPath == "" {
		*dbPath = cfg.Database
	}
	if *dbPath == "" {
		if *dbPath, err = config.DefaultDatabase(); err != nil {
			return failed(err)
		}
	}
	var thresholds alerts.Thresholds
	if *alertsPath != "" {
		if thresholds, err = alerts.Load(*alertsPath); err != nil {
			return failed(err)
		}
	}
	var static fs.FS
	if _, err := os.Stat(filepath.Join(*web, "index.html")); err != nil {
		return failed(fmt.Errorf("dashboard not built in %s (cd web && npm install && npm run build): %w", *web, err))
	}
	static = os.DirFS(*web)
	db, err := readOnly(ctx, *dbPath)
	if err != nil {
		return failed(fmt.Errorf("database: %w", err))
	}
	defer db.Close()
	ln, err := net.Listen("tcp", listenOn)
	if err != nil {
		return failed(err)
	}
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return failed(err)
	}
	handler, err := httpapi.New(httpapi.Options{Config: cfg, DB: db, Static: static, Hosts: httpapi.Hosts(port), Version: version,
		Alerts: thresholds})
	if err != nil {
		return failed(err)
	}
	// No write timeout: large packages take a while.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 2 * time.Minute}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	fmt.Fprintf(stdout, "dashboard: http://%s/ (somente esta máquina; Ctrl+C encerra)\n", ln.Addr())
	select {
	case err = <-done:
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			srv.Close()
		}
		err = <-done
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return failed(err)
	}
	return 0
}
