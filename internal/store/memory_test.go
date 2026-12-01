package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"agentops/internal/config"
)

func TestMemoryApply(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	cfg, err := config.New(config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{root},
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMemory(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ev := func(id string) Event {
		return Event{Source: "test", Provider: "claude", Account: "claude2", CWD: cfg.Projects[0].Roots[0],
			NativeID: id, Kind: "message.user"}
	}
	cursor := &Cursor{SourceID: "f", Offset: 10}

	// A rejected event leaves nothing behind, not even the cursor.
	outside, secret := ev("b"), ev("sk-"+strings.Repeat("A1b2", 8))
	outside.CWD = "/elsewhere"
	for bad, want := range map[*Event]error{&outside: config.ErrUnauthorized, &secret: ErrInvalidEvent} {
		if _, err := m.Apply(ctx, Batch{Events: []Event{ev("a"), *bad}, Next: cursor}); !errors.Is(err, want) {
			t.Fatalf("error %v, want %v", err, want)
		}
		if c, _ := m.Cursor(ctx, "f"); c != nil || len(m.Records()) != 0 {
			t.Fatalf("failed batch persisted cursor=%v records=%d", c, len(m.Records()))
		}
	}

	res, err := m.Apply(ctx, Batch{Events: []Event{ev("a"), ev("a")}, Next: cursor})
	if err != nil || res != (Result{Inserted: 1, Duplicates: 1}) {
		t.Fatalf("first apply: %+v %v", res, err)
	}
	if _, err := m.Apply(ctx, Batch{Events: []Event{ev("c")}, Next: cursor}); !errors.Is(err, ErrCursorConflict) {
		t.Fatalf("stale cursor: %v", err)
	}
	res, err = m.Apply(ctx, Batch{Events: []Event{ev("a")}, Prev: cursor, Next: &Cursor{SourceID: "f", Offset: 20}})
	if err != nil || res != (Result{Duplicates: 1}) || len(m.Records()) != 1 {
		t.Fatalf("reapply: %+v %v records=%d", res, err, len(m.Records()))
	}
}
