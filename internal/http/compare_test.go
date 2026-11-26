package httpapi

import (
	"strings"
	"testing"

	"agentops/internal/metrics/alerts"
	"agentops/internal/store"
)

func TestCompareAndAlerts(t *testing.T) {
	e := setup(t, "content")
	ts := func(s string) *string { return &s }
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		e.add(store.Event{NativeID: "rep" + id, SourceSessionID: "s1", Kind: "tool.started", CorrelationID: "k" + id,
			Timestamp:       ts("2026-11-26T13:00:0" + string(rune('0'+i)) + "Z"),
			PayloadMetadata: map[string]any{"tool": "Bash", "level": "call"},
			Content:         &store.Content{Text: "ls INPUT-MARKER"}})
	}
	v, body := e.get(t, "/api/alerts?period=today")
	rules := map[string]map[string]any{}
	for _, r := range at(v, "alerts.rules").([]any) {
		m := r.(map[string]any)
		rules[m["rule"].(string)] = m
	}
	if rules[alerts.Repetition]["status"] != alerts.Fired || at(rules[alerts.Repetition], "alerts.0.value") != 5.0 ||
		rules[alerts.Consumption]["status"] != alerts.Insufficient || rules[alerts.Account]["status"] != alerts.OK {
		t.Error("alerts:", body)
	}
	if strings.Contains(body, "MARKER") || strings.Contains(body, secret) {
		t.Error("alerts carry content:", body)
	}

	// Data of an account later removed from the allowlist is reported.
	e.cfg.Projects[0].Sources = e.cfg.Projects[0].Sources[:1]
	v, body = e.get(t, "/api/alerts?period=all")
	if at(v, "alerts.rules.5.status") != alerts.Fired || at(v, "alerts.rules.5.alerts.0.subject") != "codex/codex" {
		t.Error("account:", body)
	}

	v, body = e.get(t, "/api/compare?period=today&by=strategy")
	if at(v, "cohorts.tasks") != 1.0 || at(v, "periods.previous.events") != 0.0 ||
		at(v, "periods.previous.tokens.input_total") != nil || !strings.Contains(body, "no_comparable_stratum") {
		t.Error("compare:", body)
	}
	if v, _ = e.get(t, "/api/compare?period=all"); v["periods"] != nil {
		t.Error("open period has no previous")
	}
	for _, bad := range []string{"by=agent", "min_n=0", "min_n=x"} {
		if w := e.do("GET", "/api/compare?"+bad, "", nil); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	for _, path := range []string{"/api/compare", "/api/alerts"} {
		if w := e.do("GET", path, "", map[string]string{"Origin": "https://evil.example"}); w.Code != 403 {
			t.Error(path, "external origin:", w.Code)
		}
	}
}
