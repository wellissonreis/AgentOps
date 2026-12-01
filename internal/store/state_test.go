package store

import (
	"context"
	"reflect"
	"testing"

	"agentops/internal/config"
)

// fill sets every field reachable from v, so that a field added to Record or
// Cursor and forgotten by the encoder fails the round trip.
func fill(v reflect.Value, n *int) {
	*n++
	switch v.Kind() {
	case reflect.String:
		v.SetString("v" + string(rune('a'+*n%26)))
	case reflect.Int, reflect.Int64:
		v.SetInt(int64(*n))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), n)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		fill(v.Index(0), n)
		fill(v.Index(1), n)
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i), n)
		}
	default:
		panic("fill: " + v.Kind().String())
	}
}

func TestMemoryState(t *testing.T) {
	cfg, err := config.New(config.Config{Projects: []config.Project{{Slug: "demo", Roots: []string{t.TempDir()},
		Sources: []config.Source{{Provider: "claude", Account: "claude2"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	newMemory := func() *Memory {
		m, err := NewMemory(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := newMemory()
	var n int
	var full, other Record
	var cursor Cursor
	fill(reflect.ValueOf(&full).Elem(), &n)
	fill(reflect.ValueOf(&cursor).Elem(), &n)
	full.EventID, other.EventID = "full", "empty"
	*full.NativeOffset, *full.Usage.CacheRead = 0, -1<<62
	full.ReasoningEffort = "" // kept per session
	zero := other
	zero.Usage = &Usage{} // nil counters stay nil, never zero
	zero.EventID = "nil-counters"
	// Records without a time sort last, by event id.
	m.events = []Record{full, other, zero}
	m.unsorted = true
	m.efforts = map[string]string{full.SessionID: "high"}
	m.cursors = map[string]Cursor{cursor.SourceID: cursor}
	m.contentBytes = 123

	data, err := m.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	got := newMemory()
	if err := got.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if got.unsorted {
		t.Error("saved records are not in order")
	}
	for name, pair := range map[string][2]any{"records": {got.events, m.events},
		"efforts": {got.efforts, m.efforts},
		"cursors": {got.cursors, m.cursors}, "content bytes": {got.contentBytes, m.contentBytes}} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("%s: %+v, want %+v", name, pair[0], pair[1])
		}
	}

	// Damaged data is refused and leaves the store as it was.
	for cut := range len(data) {
		bad := newMemory()
		if err := bad.UnmarshalBinary(data[:cut]); err == nil || len(bad.events)+len(bad.cursors) != 0 {
			t.Fatalf("truncated at %d: %v", cut, err)
		}
	}
	for i := range data {
		b := append([]byte(nil), data...)
		b[i] ^= 0xff
		_ = newMemory().UnmarshalBinary(b) // must not panic
	}
}

// Version moves only when something stored changes, so that an unchanged state
// need not be saved again.
func TestMemoryVersion(t *testing.T) {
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
	b := Batch{Events: []Event{{Source: "test", Provider: "claude", Account: "claude2", CWD: cfg.Projects[0].Roots[0],
		NativeID: "a", Kind: "message.user"}}, Next: &Cursor{SourceID: "f", Offset: 1}}
	if _, err := m.Apply(ctx, b); err != nil {
		t.Fatal(err)
	}
	v := m.Version()
	if v == 0 {
		t.Fatal("version did not move")
	}
	b.Prev = b.Next
	if _, err := m.Apply(ctx, b); err != nil || m.Version() != v {
		t.Fatalf("duplicate moved the version: %d -> %d %v", v, m.Version(), err)
	}
	b.Next = &Cursor{SourceID: "f", Offset: 2}
	if _, err := m.Apply(ctx, b); err != nil || m.Version() == v {
		t.Fatalf("cursor change: %d -> %d %v", v, m.Version(), err)
	}
}
