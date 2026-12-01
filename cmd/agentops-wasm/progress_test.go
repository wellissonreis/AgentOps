//go:build !js

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The progress covers exactly the files the importers visit and changes nothing.
func TestProgress(t *testing.T) {
	d := newDirs(t)
	files := d.fixtures(t)
	// Outside the allowlist: neither read nor counted.
	files[filepath.Join(d.claude, "projects", "-elsewhere", "x.jsonl")] = "{}\n"
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var size int64
	for _, text := range files {
		size += int64(len(text))
	}
	size -= 3

	req := d.request("metadata")
	var plain, observed session
	want, err := plain.run(context.Background(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen []Progress
	got, err := observed.run(context.Background(), req, func(p Progress) { seen = append(seen, p) })
	if err != nil {
		t.Fatal(err)
	}
	encode := func(r Response) string {
		for i := range r.Events {
			r.Events[i].IngestedAt = r.Events[0].IngestedAt
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if a, b := canonical(t, []byte(encode(want))), canonical(t, []byte(encode(got))); a != b {
		t.Error("the callback changed the result")
	}

	var prev Progress
	sources := map[string]bool{}
	for _, p := range seen {
		if p.FilesDone < prev.FilesDone || p.BytesDone < prev.BytesDone || p.FilesDone > p.FilesTotal || p.BytesDone > p.BytesTotal {
			t.Fatalf("not monotonic: %+v after %+v", p, prev)
		}
		sources[p.Source], prev = true, p
	}
	if want := len(files) - 1; prev.FilesDone != want || prev.FilesTotal != want || prev.BytesDone != size || prev.BytesTotal != size {
		t.Errorf("last = %+v, want %d files, %d bytes", prev, want, size)
	}
	if !sources["claude"] || !sources["codex"] || !sources["report"] {
		t.Errorf("sources = %v", sources)
	}
}
