// Package alerts evaluates deterministic, configurable rules over stored
// events. Every alert carries its evidence, denominator and limit; a rule
// without enough data says so instead of reporting zero.
package alerts

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"agentops/internal/metrics"
	ctxdiag "agentops/internal/metrics/context"
)

// Rules.
const (
	Consumption = "atypical_consumption"
	Repetition  = "tool_repetition"
	Rereads     = "repeated_reads"
	Waiting     = "waiting"
	Blocked     = "blocked"
	Account     = "account"
)

var rules = []string{Consumption, Repetition, Rereads, Waiting, Blocked, Account}

// Statuses of a rule.
const (
	Fired        = "alert"
	OK           = "ok"
	Insufficient = "insufficient_data"
	Disabled     = "disabled"
)

// maxListed bounds the alerts shown per rule; Total counts all of them.
const maxListed = 50

// Thresholds are the configurable limits. Zero values mean the defaults.
type Thresholds struct {
	// A session fires above ConsumptionFactor times the median of the other
	// sessions of its provider and models, and above ConsumptionMinTokens.
	ConsumptionFactor    float64 `json:"consumption_factor,omitempty"`
	ConsumptionMinTokens int64   `json:"consumption_min_tokens,omitempty"`
	ConsumptionBaseline  int     `json:"consumption_baseline_sessions,omitempty"`
	// ToolRepeats identical calls of a tool in a session fire.
	ToolRepeats int `json:"tool_repeats,omitempty"`
	// Reads counts the first read too.
	Reads       int `json:"reads,omitempty"`
	WaitMinutes int `json:"wait_minutes,omitempty"`
	Blocks      int `json:"blocks,omitempty"`
	// Accounts expected, as provider/account; empty means the project allowlist.
	Accounts []string `json:"accounts,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

// WithDefaults fills unset limits.
func (t Thresholds) WithDefaults() Thresholds {
	t.ConsumptionFactor = cmp.Or(t.ConsumptionFactor, 3)
	t.ConsumptionMinTokens = cmp.Or(t.ConsumptionMinTokens, 200_000)
	t.ConsumptionBaseline = cmp.Or(t.ConsumptionBaseline, 5)
	t.ToolRepeats = cmp.Or(t.ToolRepeats, 5)
	t.Reads = cmp.Or(t.Reads, 4)
	t.WaitMinutes = cmp.Or(t.WaitMinutes, 30)
	t.Blocks = cmp.Or(t.Blocks, 1)
	return t
}

func (t Thresholds) validate() error {
	if t.ConsumptionFactor < 0 || t.ConsumptionMinTokens < 0 || t.ConsumptionBaseline < 0 || t.ToolRepeats < 0 ||
		t.Reads < 0 || t.WaitMinutes < 0 || t.Blocks < 0 {
		return errors.New("alert limits must not be negative")
	}
	if t.ToolRepeats == 1 || t.Reads == 1 {
		return errors.New("a repetition limit needs at least 2")
	}
	for _, r := range t.Disabled {
		if !slices.Contains(rules, r) {
			return fmt.Errorf("unknown rule %q (%s)", r, strings.Join(rules, ", "))
		}
	}
	return nil
}

// Load reads a thresholds file.
func Load(path string) (Thresholds, error) {
	var t Thresholds
	f, err := os.Open(path)
	if err != nil {
		return t, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return t, fmt.Errorf("parse alerts: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return t, errors.New("parse alerts: trailing data")
	}
	return t, t.validate()
}

// SourceCount counts the stored events of one provider/account.
type SourceCount struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Events   int    `json:"events"`
}

// Input is what the rules read. Events are the selection, in time order.
// Accounts must count every stored source of the project, allowed or not.
type Input struct {
	Events   []ctxdiag.Event
	Tasks    []metrics.Task
	Accounts []SourceCount
	Expected []string // provider/account
}

// Alert is one finding. Value and Limit are in the unit of the rule.
type Alert struct {
	Subject     string   `json:"subject"`
	Value       float64  `json:"value"`
	Limit       float64  `json:"limit"`
	Denominator int      `json:"denominator"`
	Evidence    string   `json:"evidence"`
	SessionID   string   `json:"session_id,omitempty"` // internal id
	TaskID      string   `json:"task_id,omitempty"`
	EventIDs    []string `json:"event_ids,omitempty"`
}

// Rule is the result of one rule. Evaluated is how many subjects had the data
// the rule needs; Missing how many did not.
type Rule struct {
	Rule       string  `json:"rule"`
	Status     string  `json:"status"`
	Unit       string  `json:"unit"`
	Definition string  `json:"definition"`
	Limit      float64 `json:"limit"`
	Evaluated  int     `json:"evaluated"`
	Missing    int     `json:"missing"`
	Total      int     `json:"total_alerts"`
	Alerts     []Alert `json:"alerts"`
}

// Report lists every rule, fired or not.
type Report struct {
	Thresholds Thresholds `json:"thresholds"`
	Rules      []Rule     `json:"rules"`
	Note       string     `json:"note"`
}

// Evaluate runs the rules.
func Evaluate(in Input, t Thresholds) Report {
	t = t.WithDefaults()
	rows := make([]metrics.Row, len(in.Events))
	for i := range in.Events {
		rows[i] = in.Events[i].Row
	}
	rep := Report{Thresholds: t, Note: "alerta é um sinal para conferir a evidência; não prova desperdício nem causa"}
	for _, r := range []Rule{
		consumption(rows, t), repetition(in.Events, t), rereads(in.Events, t),
		waiting(in.Tasks, t), blocked(in.Tasks, t), accounts(in.Accounts, in.Expected, t),
	} {
		slices.SortStableFunc(r.Alerts, func(a, b Alert) int {
			return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(a.Subject, b.Subject))
		})
		r.Total = len(r.Alerts)
		switch {
		case slices.Contains(t.Disabled, r.Rule):
			r.Status, r.Alerts, r.Total = Disabled, nil, 0
		case r.Total > 0:
			r.Status = Fired
		case r.Evaluated == 0:
			r.Status = Insufficient
		default:
			r.Status = OK
		}
		r.Alerts = append([]Alert{}, r.Alerts[:min(len(r.Alerts), maxListed)]...)
		rep.Rules = append(rep.Rules, r)
	}
	return rep
}

func consumption(rows []metrics.Row, t Thresholds) Rule {
	r := Rule{Rule: Consumption, Unit: "tokens", Limit: t.ConsumptionFactor,
		Definition: fmt.Sprintf("sessão com entrada+saída acima de %g× a mediana das outras sessões do mesmo provider e modelos "+
			"(base mínima %d) e acima de %d tokens", t.ConsumptionFactor, t.ConsumptionBaseline, t.ConsumptionMinTokens)}
	cohorts := map[string][]metrics.Session{}
	total := func(s metrics.Session) int64 { return *s.Tokens.InputTotal + *s.Tokens.OutputTotal }
	for _, s := range metrics.Aggregate(&metrics.Dataset{Rows: rows}).BySession {
		// A session lacking either side would look smaller than it is.
		in, out := s.Tokens.InputTotal, s.Tokens.OutputTotal
		if in == nil || out == nil {
			r.Missing++
			continue
		}
		k := s.Provider + " " + strings.Join(s.Models, "+")
		cohorts[k] = append(cohorts[k], s)
	}
	for _, k := range slices.Sorted(maps.Keys(cohorts)) {
		list := cohorts[k]
		if len(list)-1 < t.ConsumptionBaseline {
			r.Missing += len(list)
			continue
		}
		slices.SortFunc(list, func(a, b metrics.Session) int { return cmp.Compare(total(a), total(b)) })
		for i, s := range list {
			r.Evaluated++
			n := len(list) - 1
			// at skips the session itself in the sorted cohort.
			at := func(j int) float64 {
				if j >= i {
					j++
				}
				return float64(total(list[j]))
			}
			median := (at((n-1)/2) + at(n/2)) / 2
			v := total(s)
			if v <= t.ConsumptionMinTokens || float64(v) <= t.ConsumptionFactor*median {
				continue
			}
			r.Alerts = append(r.Alerts, Alert{Subject: s.SourceSessionID, Value: float64(v),
				Limit: max(t.ConsumptionFactor*median, float64(t.ConsumptionMinTokens)), Denominator: n, SessionID: s.SessionID,
				Evidence: fmt.Sprintf("%d tokens; mediana de %d outras sessões (%s): %.0f", v, n, strings.TrimSpace(k), median)})
		}
	}
	return r
}

type repeatKey struct{ session, tool, sha string }

func repetition(events []ctxdiag.Event, t Thresholds) Rule {
	r := Rule{Rule: Repetition, Unit: "chamadas", Limit: float64(t.ToolRepeats),
		Definition: fmt.Sprintf("mesma ferramenta com entrada idêntica (hash do conteúdo completo) %d+ vezes na sessão; "+
			"entradas ausentes, cortadas ou redigidas não são comparadas", t.ToolRepeats)}
	groups := map[repeatKey][]*ctxdiag.Event{}
	calls := map[string]int{} // comparable calls per session
	var order []repeatKey
	for i := range events {
		e := &events[i]
		if e.Kind != "tool.started" || e.Metadata["level"] == "item" {
			continue
		}
		if e.SHA256 == "" || !e.Complete || e.SessionID == "" {
			r.Missing++
			continue
		}
		r.Evaluated++
		calls[e.SessionID]++
		tool, _ := e.Metadata["tool"].(string)
		k := repeatKey{e.SessionID, cmp.Or(tool, "unknown"), e.SHA256}
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], e)
	}
	for _, k := range order {
		g := groups[k]
		if len(g) < t.ToolRepeats {
			continue
		}
		r.Alerts = append(r.Alerts, Alert{Subject: g[0].SourceSessionID + " " + k.tool, Value: float64(len(g)), Limit: r.Limit,
			Denominator: calls[k.session], SessionID: k.session, EventIDs: ids(g),
			Evidence: fmt.Sprintf("%d chamadas idênticas de %s em %d chamadas comparáveis da sessão (hash %.12s)",
				len(g), k.tool, calls[k.session], k.sha)})
	}
	return r
}

func ids(events []*ctxdiag.Event) []string {
	var out []string
	for _, e := range events[:min(len(events), 10)] {
		out = append(out, e.EventID)
	}
	return out
}

func rereads(events []ctxdiag.Event, t Thresholds) Rule {
	r := Rule{Rule: Rereads, Unit: "leituras", Limit: float64(t.Reads),
		Definition: fmt.Sprintf("mesmo caminho e faixa lidos %d+ vezes na sessão, sem contar releituras de conteúdo alterado "+
			"ou posteriores a compactação", t.Reads)}
	d := ctxdiag.Analyze(events, nil, nil)
	r.Evaluated, r.Missing = d.Reads-d.ReadsNoPath, d.ReadsNoPath
	internal := map[string]string{} // event id to internal session id
	for i := range events {
		internal[events[i].EventID] = events[i].SessionID
	}
	type group struct {
		first           ctxdiag.Reread
		reads, verified int
		ids             []string
	}
	groups := map[[3]string]*group{}
	var order [][3]string
	for _, x := range d.Rereads {
		if x.Class == ctxdiag.DifferentContent || x.AfterCompaction {
			continue
		}
		k := [3]string{internal[x.EventIDs[1]], x.Path, x.Range}
		g := groups[k]
		if g == nil {
			g = &group{first: x, reads: 1, ids: []string{x.EventIDs[0]}}
			groups[k], order = g, append(order, k)
		}
		g.reads++
		if x.Class == ctxdiag.SameContent {
			g.verified++
		}
		if len(g.ids) < 10 {
			g.ids = append(g.ids, x.EventIDs[1])
		}
	}
	for _, k := range order {
		g := groups[k]
		if g.reads < t.Reads {
			continue
		}
		subject := g.first.SessionID + " " + g.first.Path
		if g.first.Range != "" {
			subject += " [" + g.first.Range + "]"
		}
		r.Alerts = append(r.Alerts, Alert{Subject: subject, Value: float64(g.reads), Limit: r.Limit, Denominator: r.Evaluated,
			SessionID: k[0], EventIDs: g.ids,
			Evidence: fmt.Sprintf("%d leituras; %d releituras com conteúdo comprovadamente igual, %d apenas potenciais; "+
				"denominador: leituras com caminho no recorte", g.reads, g.verified, g.reads-1-g.verified)})
	}
	return r
}

func waiting(tasks []metrics.Task, t Thresholds) Rule {
	limit := int64(t.WaitMinutes) * 60_000
	r := Rule{Rule: Waiting, Unit: "minutos", Limit: float64(t.WaitMinutes),
		Definition: fmt.Sprintf("espera instrumentada da ficha (dispatched/blocked → started, intervalos completos) acima de %d min", t.WaitMinutes)}
	var over []metrics.Task
	for _, x := range tasks {
		p, ok := x.Phases["waiting"]
		if !ok || p.WallMS == nil {
			r.Missing++
			continue
		}
		r.Evaluated++
		if *p.WallMS > limit {
			over = append(over, x)
		}
	}
	for _, x := range over {
		p := x.Phases["waiting"]
		r.Alerts = append(r.Alerts, Alert{Subject: x.ID, Value: float64(*p.WallMS) / 60_000, Limit: r.Limit, Denominator: r.Evaluated,
			TaskID: x.ID, Evidence: fmt.Sprintf("%d intervalo(s) completo(s), %d incompleto(s); denominador: fichas com espera medida",
				p.Intervals, p.Incomplete)})
	}
	return r
}

func blocked(tasks []metrics.Task, t Thresholds) Rule {
	r := Rule{Rule: Blocked, Unit: "eventos", Limit: float64(t.Blocks),
		Definition: fmt.Sprintf("ficha com %d+ eventos worker.blocked ou worker.failed declarados", t.Blocks)}
	for _, x := range tasks {
		if len(x.Attempts) == 0 {
			r.Missing++
			continue
		}
		r.Evaluated++
		var found []string
		for _, s := range x.Timeline {
			if s.Kind == "worker.blocked" || s.Kind == "worker.failed" {
				found = append(found, s.EventID)
			}
		}
		if len(found) < t.Blocks {
			continue
		}
		r.Alerts = append(r.Alerts, Alert{Subject: x.ID, Value: float64(len(found)), Limit: r.Limit, Denominator: len(x.Attempts),
			TaskID: x.ID, EventIDs: found[:min(len(found), 10)],
			Evidence: fmt.Sprintf("%d bloqueio(s)/falha(s) em %d tentativa(s); estado atual %s", len(found), len(x.Attempts), x.State)})
	}
	return r
}

func accounts(stored []SourceCount, expected []string, t Thresholds) Rule {
	if len(t.Accounts) > 0 {
		expected = t.Accounts
	}
	r := Rule{Rule: Account, Unit: "eventos",
		Definition: "eventos armazenados de conta fora de " + strings.Join(expected, ", ") +
			"; só enxerga o que foi gravado (o import não lê outras contas)"}
	total := 0
	for _, s := range stored {
		total += s.Events
	}
	r.Evaluated = total
	for _, s := range stored {
		name := s.Provider + "/" + s.Account
		if s.Events == 0 || slices.Contains(expected, name) {
			continue
		}
		r.Alerts = append(r.Alerts, Alert{Subject: name, Value: float64(s.Events), Denominator: total,
			Evidence: fmt.Sprintf("%d de %d eventos do projeto no período", s.Events, total)})
	}
	return r
}
