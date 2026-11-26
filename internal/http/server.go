// Package httpapi serves the local read API and the dashboard files. It only
// reads the database; every metric comes from internal/metrics and packages
// come from internal/export. Nothing is ever transmitted elsewhere.
package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentops/internal/config"
	"agentops/internal/metrics/alerts"
	"agentops/internal/privacy"
)

// requestHeader must be present on state-free but sensitive POSTs: a foreign
// origin cannot send it without a preflight, which is never granted.
const requestHeader = "X-AgentOps"

// Options configure the handler. DB should be read-only and limited to one
// connection, so that PRAGMA data_version detects changes.
type Options struct {
	Config  *config.Config
	DB      *sql.DB
	Static  fs.FS    // built dashboard; nil serves the API only
	Hosts   []string // accepted Host header values (host:port)
	Version string
	Alerts  alerts.Thresholds // zero values mean the defaults
	Now     func() time.Time  // nil means time.Now
}

type server struct {
	Options
	san   *privacy.Sanitizer
	cache cache
}

// Hosts lists the accepted Host values of a loopback listener.
func Hosts(port string) []string {
	return []string{net.JoinHostPort("127.0.0.1", port), net.JoinHostPort("localhost", port), net.JoinHostPort("::1", port)}
}

// New builds the guarded handler.
func New(o Options) (http.Handler, error) {
	if o.Config == nil || o.DB == nil || len(o.Hosts) == 0 {
		return nil, errors.New("httpapi: config, database and hosts are required")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	san, err := privacy.New(o.Config.PrivacySettings().Patterns)
	if err != nil {
		return nil, err
	}
	s := &server{Options: o, san: san}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/meta", s.handle(s.meta))
	mux.HandleFunc("GET /api/version", s.handle(s.version))
	mux.HandleFunc("GET /api/overview", s.handle(s.overview))
	mux.HandleFunc("GET /api/sessions", s.handle(s.sessions))
	mux.HandleFunc("GET /api/sessions/{id}", s.handle(s.session))
	mux.HandleFunc("GET /api/tasks/{id}", s.handle(s.task))
	mux.HandleFunc("GET /api/context", s.handle(s.context))
	mux.HandleFunc("GET /api/compare", s.handle(s.compare))
	mux.HandleFunc("GET /api/alerts", s.handle(s.alerts))
	mux.HandleFunc("POST /api/export/preview", s.handle(s.exportPreview))
	mux.HandleFunc("POST /api/export", s.handle(s.exportDownload))
	// Unknown API paths never fall through to the static files.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "endpoint não encontrado")
	})
	if o.Static != nil {
		files := http.FileServerFS(o.Static)
		// A method-less "/" because "GET /" would conflict with "/api/".
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				fail(w, http.StatusMethodNotAllowed, "método não permitido")
				return
			}
			files.ServeHTTP(w, r)
		})
	}
	return s.guard(mux), nil
}

// guard rejects requests that are not local and same-origin. The Host check
// stops DNS rebinding; Origin and Sec-Fetch-Site stop other pages.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if !slices.Contains(s.Hosts, r.Host) {
			fail(w, http.StatusForbidden, "host não autorizado")
			return
		}
		if origins, ok := r.Header["Origin"]; ok && (len(origins) != 1 || origins[0] != "http://"+r.Host) {
			fail(w, http.StatusForbidden, "origem não autorizada")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				fail(w, http.StatusForbidden, "origem não autorizada")
				return
			}
		}
		if r.Method == http.MethodPost {
			kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.Header.Get(requestHeader) == "" || kind != "application/json" {
				fail(w, http.StatusForbidden, "requisição não autorizada")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// apiError carries a message that is safe to show.
type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string { return e.message }

func badRequest(message string) error { return apiError{http.StatusBadRequest, message} }
func notFound(message string) error   { return apiError{http.StatusNotFound, message} }

// handle writes the returned value as JSON; a nil value was already written.
func (s *server) handle(f func(http.ResponseWriter, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := f(w, r)
		var known apiError
		switch {
		case errors.As(err, &known):
			fail(w, known.status, known.message)
		case err != nil:
			// Details stay on the local terminal.
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			fail(w, http.StatusInternalServerError, "erro interno; veja o terminal do serve")
		case v != nil:
			respond(w, http.StatusOK, v)
		}
	}
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("response: %v", err)
	}
}

func fail(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}
