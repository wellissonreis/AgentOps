package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentops/internal/instrument"
	"agentops/internal/metrics"
)

// A task emitted through the instrument contract is reconstructed in the
// package, including evidence from before the selected period.
func TestTasksInPackage(t *testing.T) {
	o, st := setup(t)
	ctx := context.Background()
	root := o.Config.Projects[0].Roots[0]
	emit := func(kind, ts, session string) {
		r := instrument.Record{Kind: kind, Task: "T1", CWD: root, Provider: "claude", Account: "claude2",
			Origin: "script", Time: ts, SourceSession: session}
		if strings.HasPrefix(kind, "worker.") {
			r.Attempt, r.Agent = "1", "w1"
		}
		if _, _, err := instrument.Emit(ctx, st, o.Config, r); err != nil {
			t.Fatal(err)
		}
	}
	emit("task.created", "2026-11-25T11:00:00Z", "")
	emit("worker.started", "2026-11-26T11:00:00Z", "")
	emit("worker.completed", "2026-11-26T13:00:00Z", "s0") // s0 holds the usage sample
	emit("task.accepted", "2026-11-26T14:00:00Z", "")
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("RULES-MARKER "+secret), 0o600); err != nil {
		t.Fatal(err)
	}
	// A link leaving the roots is never copied.
	outside := filepath.Join(t.TempDir(), "x.md")
	if err := os.WriteFile(outside, []byte("OUTSIDE-MARKER"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}

	day := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	o.Window, o.Forensic = metrics.Window{From: day, To: day.AddDate(0, 0, 1)}, true
	p, err := MakePreview(ctx, o)
	if err != nil || p.Tasks != 1 || p.Instructions != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	o.Confirm = p.Token
	res, err := Write(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	files, m := read(t, res[0].Path)
	checkManifest(t, files, m)
	var tasks struct {
		Available bool                `json:"available"`
		Tasks     []metrics.Task      `json:"tasks"`
		Summary   metrics.TaskSummary `json:"summary"`
	}
	if err := json.Unmarshal([]byte(files["tasks.json"]), &tasks); err != nil {
		t.Fatal(err)
	}
	if !tasks.Available || len(tasks.Tasks) != 1 || tasks.Tasks[0].LeadMS == nil || *tasks.Tasks[0].LeadMS != 27*3600_000 ||
		tasks.Summary.TokensPerAccept.InputTotal == nil || *tasks.Summary.TokensPerAccept.InputTotal != 42 {
		t.Fatalf("%s", files["tasks.json"])
	}
	if !strings.Contains(files["events.jsonl"], `"attribution":"session_interval"`) {
		t.Error("usage not marked as attributed")
	}
	if !strings.Contains(files["instructions/root1-AGENTS.md"], "RULES-MARKER") {
		t.Error("missing snapshot")
	}
	for name, body := range files {
		if strings.Contains(body, secret) || strings.Contains(body, "OUTSIDE-MARKER") {
			t.Errorf("%s leaks", name)
		}
	}
	if _, ok := files["context-analysis.json"]; !ok {
		t.Error("missing context analysis")
	}
	for _, u := range m.Unavailable {
		if u.Name == "tasks" {
			t.Error("tasks declared unavailable")
		}
	}

	// A changed instruction file needs a new confirmation.
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	o.OutDir = t.TempDir()
	if _, err := Write(ctx, o); err != ErrUnconfirmed {
		t.Fatal("token did not cover snapshots:", err)
	}
}

func TestWithoutTasksNothingIsZero(t *testing.T) {
	o, _ := setup(t)
	res, err := Write(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := read(t, res[0].Path)
	if !strings.Contains(files["tasks.json"], `"available": false`) || !strings.Contains(files["tasks.json"], `"summary": null`) {
		t.Fatal(files["tasks.json"])
	}
}
