package instrument

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"agentops/internal/config"
	"agentops/internal/store"
)

func TestEmitDurableDedupAndAuthorization(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	p := config.Project{Slug: "demo", Roots: []string{root}, ContentPolicy: config.PolicyMetadata,
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}}}
	if c, err := config.Canonical(root); err == nil {
		p.Roots = []string{c}
	}
	cfg := &config.Config{Projects: []config.Project{p}}
	db := filepath.Join(t.TempDir(), "a.db")
	open := func() *store.Store {
		st, err := store.Open(ctx, db, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := open()
	r := valid()
	r.CWD = root
	id, dup, err := Emit(ctx, st, cfg, r)
	if err != nil || dup {
		t.Fatal(dup, err)
	}
	st.Close()

	st = open() // restart
	defer st.Close()
	id2, dup, err := Emit(ctx, st, cfg, r)
	if err != nil || !dup || id2 != id {
		t.Fatal(id, id2, dup, err)
	}
	other := r
	other.Attempt, other.Agent = "2", "w2"
	if _, dup, err := Emit(ctx, st, cfg, other); err != nil || dup {
		t.Fatal(dup, err)
	}
	outside, account := r, r
	outside.CWD, account.Account = t.TempDir(), "claude"
	for _, x := range []Record{outside, account} {
		if _, _, err := Emit(ctx, st, cfg, x); !errors.Is(err, config.ErrUnauthorized) {
			t.Fatal(err)
		}
	}
	got, err := Timeline(ctx, st, p, "AO-99")
	if err != nil || len(got) != 2 || got[0].EventID != id || got[1].Attempt != "2" {
		t.Fatal(got, err)
	}
}
