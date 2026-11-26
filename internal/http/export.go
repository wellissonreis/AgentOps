package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"agentops/internal/export"
)

type exportRequest struct {
	params
	Forensic bool   `json:"forensic"`
	Confirm  string `json:"confirm"`
}

// exportOptions builds the same selection as the CLI export.
func (s *server) exportOptions(w http.ResponseWriter, r *http.Request) (export.Options, exportRequest, error) {
	var req exportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return export.Options{}, req, badRequest("corpo inválido")
	}
	if _, err := dec.Token(); err != io.EOF {
		return export.Options{}, req, badRequest("corpo inválido")
	}
	// A package must never be wider than what the filters show.
	if req.Model != "" || req.Agent != "" {
		return export.Options{}, req, badRequest("o export não filtra por modelo ou agente; limpe esses filtros")
	}
	sc, err := s.resolve(req.params)
	if err != nil {
		return export.Options{}, req, err
	}
	if req.Forensic && sc.project.ContentPolicy != "content" {
		return export.Options{}, req, badRequest("export forense exige content_policy \"content\" no projeto")
	}
	return export.Options{Config: s.Config, DB: s.DB, Project: sc.project.Slug, Provider: req.Provider,
		Account: req.Account, PeriodLabel: sc.label, Window: sc.filter.Window, Location: sc.filter.Location,
		Forensic: req.Forensic, Confirm: req.Confirm, Now: s.Now(), Version: s.Version}, req, nil
}

// exportPreview writes nothing.
func (s *server) exportPreview(w http.ResponseWriter, r *http.Request) (any, error) {
	o, _, err := s.exportOptions(w, r)
	if err != nil {
		return nil, err
	}
	p, err := export.MakePreview(r.Context(), o)
	if err != nil {
		return nil, err
	}
	return map[string]any{"token": p.Token, "forensic": o.Forensic, "packages": p.Packages, "events": p.Events,
		"sessions": p.Sessions, "contents": p.Contents, "content_bytes": p.ContentBytes,
		"redactions": p.RedactionFlags, "withheld": p.Withheld, "first_ts": p.First, "last_ts": p.Last,
		"tasks": p.Tasks, "instruction_snapshots": p.Instructions}, nil
}

// exportDownload requires the token of a preview, in both modes, and removes
// the temporary package after sending it.
func (s *server) exportDownload(w http.ResponseWriter, r *http.Request) (any, error) {
	o, req, err := s.exportOptions(w, r)
	if err != nil {
		return nil, err
	}
	stale := apiError{http.StatusConflict, "confirme a prévia atual: ela é obrigatória e muda quando os dados mudam"}
	p, err := export.MakePreview(r.Context(), o)
	if err != nil {
		return nil, err
	}
	if req.Confirm != p.Token {
		return nil, stale
	}
	dir, err := os.MkdirTemp("", "agentops-export-*") // mode 0700
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	o.OutDir = dir
	results, err := export.Write(r.Context(), o)
	if errors.Is(err, export.ErrUnconfirmed) {
		return nil, stale
	}
	if err != nil {
		return nil, err
	}
	if len(results) != 1 {
		return nil, errors.New("export: expected one package")
	}
	f, err := os.Open(results[0].Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Length", strconv.FormatInt(results[0].Size, 10))
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(results[0].Path)}))
	_, _ = io.Copy(w, f) // headers are sent: the client sees a short body
	return nil, nil
}
