package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkIdleScan is the cost of a poll with nothing new: 1000 rollouts.
func BenchmarkIdleScan(b *testing.B) {
	home := b.TempDir()
	for i := range 1000 {
		dir := filepath.Join(home, "sessions", "2026", fmt.Sprint(i%10))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("rollout-%d.jsonl", i)), []byte("{}\n"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	src := CodexSource(nil, nil, home, "codex")
	b.ReportAllocs()
	for b.Loop() {
		if s, err := src.Scan(); err != nil || s.Files != 1000 {
			b.Fatal(s, err)
		}
	}
}
