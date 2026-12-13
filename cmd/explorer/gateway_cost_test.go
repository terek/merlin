package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/pricing"
)

const (
	gwModel      = "gateway-model-x"
	gwSession    = "31313131-0000-4000-8000-000000000001"
	gwSubagent   = "a31e0c0de0000001"
	gwReportedUS = 3.00
)

// gatewayEnv builds, by hand, a session whose main thread runs a gateway model that no
// price table knows, with a subagent on a Claude model. Claude Code's cost-state reports
// $3.00 for the gateway model. prices, when not nil, is written to config.json.
// It returns the environment and the price of the subagent's tokens.
func gatewayEnv(t *testing.T, prices map[string]pricing.Price) (*readEnv, float64) {
	t.Helper()
	e := &readEnv{t: t, home: t.TempDir(), claud: t.TempDir()}
	if prices != nil {
		b, err := json.Marshal(map[string]any{"prices": prices})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(e.home, "config.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	proj := filepath.Join(e.claud, "projects", "-home-dev-acme-gateway")
	subDir := filepath.Join(proj, gwSession, "subagents")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := func(v map[string]any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	common := func(side bool, ts, uuid, parent string) map[string]any {
		m := map[string]any{"uuid": uuid, "parentUuid": nil, "isSidechain": side, "timestamp": ts, "sessionId": gwSession,
			"cwd": "/home/dev/acme/gateway", "gitBranch": "main", "version": "2.1.300", "entrypoint": "cli"}
		if parent != "" {
			m["parentUuid"] = parent
		}
		if side {
			m["agentId"] = gwSubagent
		}
		return m
	}
	with := func(m map[string]any, kv ...any) map[string]any {
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	gwUsage := map[string]any{"input_tokens": 1000, "output_tokens": 100, "cache_read_input_tokens": 500,
		"cache_creation_input_tokens": 2000, "cache_creation": map[string]any{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": 0},
		"iterations": []any{}, "inference_geo": "", "service_tier": "standard", "speed": "standard"}
	var main []string
	main = append(main, line(with(common(false, "2026-09-15T10:00:00Z", "31010000-0000-4000-9000-000000000001", ""),
		"type", "user", "message", map[string]any{"role": "user", "content": "work through the backlog"},
		"origin", map[string]any{"kind": "human"}, "promptSource", "typed")))
	parent := "31010000-0000-4000-9000-000000000001"
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("chatcmpl-9f8e7d6c5b4a%04x", i)
		// one response, written as two records that share the id; requestId is null
		for part := 0; part < 2; part++ {
			uuid := fmt.Sprintf("31010000-0000-4000-9000-0000000001%02d", i*2+part)
			content := []any{map[string]any{"type": "text", "text": fmt.Sprintf("step %d", i)}}
			stop := any(nil)
			if part == 1 {
				stop = "end_turn"
			}
			main = append(main, line(with(common(false, fmt.Sprintf("2026-09-15T10:00:%02dZ", i*4+part), uuid, parent),
				"type", "assistant", "requestId", nil, "message", map[string]any{"id": id, "type": "message", "role": "assistant",
					"model": gwModel, "content": content, "stop_reason": stop, "stop_sequence": nil, "usage": gwUsage})))
			parent = uuid
		}
	}
	// record types Merlin does not model: counted, never fatal
	for _, typ := range []string{"api-request", "api-request-blob", "api-request-shape", "atis-latch", "tools-used"} {
		main = append(main, line(map[string]any{"type": typ, "sessionId": gwSession, "timestamp": "2026-09-15T10:00:30Z"}))
	}

	// the subagent: Claude model, msg_ ids
	subTok := model.Tokens{Input: 2000, Output: 200, CacheWrite5m: 1000}
	var sub []string
	sub = append(sub, line(with(common(true, "2026-09-15T10:00:06Z", "31030000-0000-4000-9000-000000000001", ""),
		"type", "user", "message", map[string]any{"role": "user", "content": "look around"},
		"origin", map[string]any{"kind": "human"}, "promptSource", "typed")))
	for i := 1; i <= 2; i++ {
		sub = append(sub, line(with(common(true, fmt.Sprintf("2026-09-15T10:00:%02dZ", 6+i), fmt.Sprintf("31030000-0000-4000-9000-00000000010%d", i),
			"31030000-0000-4000-9000-000000000001"), "type", "assistant", "requestId", fmt.Sprintf("req_msg_gw_%d", i),
			"message", map[string]any{"id": fmt.Sprintf("msg_gw_%d", i), "type": "message", "role": "assistant", "model": "claude-sonnet-5-5",
				"content": []any{map[string]any{"type": "text", "text": "looked"}}, "stop_reason": "end_turn", "stop_sequence": nil,
				"usage": map[string]any{"input_tokens": 1000, "output_tokens": 100, "cache_read_input_tokens": 0,
					"cache_creation_input_tokens": 500, "cache_creation": map[string]any{"ephemeral_5m_input_tokens": 500, "ephemeral_1h_input_tokens": 0},
					"service_tier": "standard", "speed": "standard"}})))
	}
	subCost, ok := pricing.Default().Cost("claude-sonnet-5-5", subTok, false)
	if !ok {
		t.Fatal("claude-sonnet-5-5 has no built-in price")
	}
	subUSD := math.Round(subCost.USD*1e6) / 1e6
	main = append(main, line(map[string]any{"type": "cost-state", "sessionId": gwSession, "startTime": 1789466400000,
		"totalCostUSD": subUSD + gwReportedUS, "totalAPIDuration": 4000, "totalLinesAdded": 0, "totalLinesRemoved": 0,
		"modelUsage": map[string]any{
			gwModel: map[string]any{"inputTokens": 3000, "outputTokens": 300, "cacheReadInputTokens": 1500,
				"cacheCreationInputTokens": 6000, "webSearchRequests": 0, "costUSD": gwReportedUS},
			"claude-sonnet-5-5": map[string]any{"inputTokens": 2000, "outputTokens": 200, "cacheReadInputTokens": 0,
				"cacheCreationInputTokens": 1000, "webSearchRequests": 0, "costUSD": subUSD},
		}}))

	write := func(path string, lines []string) {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(proj, gwSession+".jsonl"), main)
	write(filepath.Join(subDir, "agent-"+gwSubagent+".jsonl"), sub)
	meta := `{"agentType":"general-purpose","description":"look around","spawnDepth":1,"model":"sonnet","pickedEffortModel":"` + gwModel + `"}`
	if err := os.WriteFile(filepath.Join(subDir, "agent-"+gwSubagent+".meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errs, code := e.run(nil, "scan", "--quiet"); code != 0 {
		t.Fatalf("scan: code %d\n%s\n%s", code, out, errs)
	}
	return e, subUSD
}

type gwCost struct {
	Rows []struct {
		Key          string  `json:"key"`
		TotalUSD     float64 `json:"totalUSD"`
		UncountedUSD float64 `json:"uncountedUSD"`
	} `json:"rows"`
	Total struct {
		TotalUSD     float64 `json:"totalUSD"`
		UncountedUSD float64 `json:"uncountedUSD"`
		LowerBound   bool    `json:"lowerBound"`
	} `json:"total"`
	Unpriced []struct {
		Model        string  `json:"model"`
		Sessions     int     `json:"sessions"`
		UncountedUSD float64 `json:"uncountedUSD"`
	} `json:"unpriced"`
}

func (c gwCost) row(key string) (usd, uncounted float64, ok bool) {
	for _, r := range c.Rows {
		if r.Key == key {
			return r.TotalUSD, r.UncountedUSD, true
		}
	}
	return 0, 0, false
}

func gatewayCost(t *testing.T, e *readEnv) gwCost {
	t.Helper()
	out, errs, code := e.run(nil, "cost", "--by", "model", "--json")
	if code != 0 {
		t.Fatalf("cost: code %d\n%s", code, errs)
	}
	var c gwCost
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return c
}

type gwSessionOut struct {
	Session struct {
		Cost gwSessionCost `json:"cost"`
	} `json:"session"`
	Digest struct {
		Reported *struct {
			UncountedUSD float64 `json:"uncountedUSD"`
			RateDiffUSD  float64 `json:"rateDiffUSD"`
			Windows      []struct {
				TotalUSD     float64 `json:"totalUSD"`
				UncountedUSD float64 `json:"uncountedUSD"`
				RateDiffUSD  float64 `json:"rateDiffUSD"`
			} `json:"windows"`
		} `json:"reported"`
	} `json:"digest"`
}

type gwSessionCost struct {
	ReportedUSD  float64 `json:"reportedUSD"`
	UncountedUSD float64 `json:"uncountedUSD"`
	OverheadUSD  float64 `json:"overheadUSD"`
	BestUSD      float64 `json:"bestUSD"`
	LowerBound   bool    `json:"lowerBound"`
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// gatewayShow reads the session with `merlin show`.
func gatewayShow(t *testing.T, e *readEnv) gwSessionOut {
	t.Helper()
	out, errs, code := e.run(nil, "show", gwSession[:8], "--json")
	if code != 0 {
		t.Fatalf("show: code %d\n%s", code, errs)
	}
	var s gwSessionOut
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return s
}

// Claude Code's own price for a model Merlin cannot price is not Merlin's spend: it is
// shown under the model's name, left out of the total, and the session is a lower bound.
func TestGatewayModelWithoutPriceIsUncounted(t *testing.T) {
	e, subUSD := gatewayEnv(t, nil)
	c := gatewayCost(t, e)

	if usd, unc, ok := c.row("(overhead)"); ok {
		t.Errorf("(overhead) row = $%g, uncounted $%g; a fully explained window has no overhead row at all", usd, unc)
	}
	_, unc, ok := c.row(gwModel)
	if !ok || !near(unc, gwReportedUS) {
		t.Errorf("row %s: present %v, uncountedUSD %.4f, want %.2f", gwModel, ok, unc, gwReportedUS)
	}
	if usd, _, _ := c.row(gwModel); usd > 1e-6 {
		t.Errorf("row %s costs $%.4f, want nothing counted", gwModel, usd)
	}
	if !near(c.Total.TotalUSD, subUSD) || !near(c.Total.UncountedUSD, gwReportedUS) {
		t.Errorf("total %.6f (uncounted %.4f), want %.6f (uncounted %.2f)", c.Total.TotalUSD, c.Total.UncountedUSD, subUSD, gwReportedUS)
	}
	if len(c.Unpriced) != 1 || c.Unpriced[0].Model != gwModel || c.Unpriced[0].Sessions != 1 || !near(c.Unpriced[0].UncountedUSD, gwReportedUS) {
		t.Errorf("unpriced = %+v, want %s in 1 session at %.2f", c.Unpriced, gwModel, gwReportedUS)
	}

	s := gatewayShow(t, e)
	if s.Digest.Reported == nil || len(s.Digest.Reported.Windows) != 1 {
		t.Fatalf("reported = %+v", s.Digest.Reported)
	}
	if w := s.Digest.Reported.Windows[0]; !near(w.UncountedUSD, gwReportedUS) || !near(w.TotalUSD, subUSD+gwReportedUS) || !near(w.RateDiffUSD, 0) {
		t.Errorf("window = %+v, want uncounted %.2f, total %.6f, no rate diff", w, gwReportedUS, subUSD+gwReportedUS)
	}
	if k := s.Session.Cost; !near(k.OverheadUSD, 0) || !near(k.UncountedUSD, gwReportedUS) || !near(k.BestUSD, subUSD) || !near(k.ReportedUSD, subUSD) || !k.LowerBound {
		t.Errorf("session cost = %+v, want overhead 0, uncounted %.2f, best %.6f, lower bound", k, gwReportedUS, subUSD)
	}
}

// A config.json price of 0 says the model is free to the user: Claude Code's figure for it is
// not counted either, and the session is no lower bound.
func TestGatewayModelPricedFreeInConfig(t *testing.T) {
	e, subUSD := gatewayEnv(t, map[string]pricing.Price{gwModel: {}})
	c := gatewayCost(t, e)
	if _, unc, ok := c.row(gwModel); !ok || !near(unc, gwReportedUS) {
		t.Errorf("row %s: present %v, uncountedUSD %.4f, want %.2f", gwModel, ok, unc, gwReportedUS)
	}
	if len(c.Unpriced) != 0 {
		t.Errorf("unpriced = %+v, want none: the model has a price", c.Unpriced)
	}
	s := gatewayShow(t, e)
	if k := s.Session.Cost; !near(k.OverheadUSD, 0) || !near(k.UncountedUSD, gwReportedUS) || !near(k.BestUSD, subUSD) || k.LowerBound {
		t.Errorf("session cost = %+v, want overhead 0, uncounted %.2f, best %.6f, exact", k, gwReportedUS, subUSD)
	}
	if s.Digest.Reported == nil || !near(s.Digest.Reported.RateDiffUSD, 0) || !near(s.Digest.Reported.UncountedUSD, gwReportedUS) {
		t.Errorf("reported = %+v, want no rate diff and uncounted %.2f", s.Digest.Reported, gwReportedUS)
	}
}

// A non-zero config.json price counts Merlin's price of the reported tokens; only the rest of
// Claude Code's figure is left out.
func TestGatewayModelPricedInConfig(t *testing.T) {
	price := pricing.Price{Input: 1, Output: 4, CacheRead: 0.1}
	e, subUSD := gatewayEnv(t, map[string]pricing.Price{gwModel: price})
	tbl, err := pricing.WithOverrides(map[string]pricing.Price{gwModel: price})
	if err != nil {
		t.Fatal(err)
	}
	mc, ok := tbl.Cost(gwModel, model.Tokens{Input: 3000, Output: 300, CacheRead: 1500, CacheWrite5m: 6000}, false)
	if !ok || mc.USD <= 0 || mc.USD >= gwReportedUS {
		t.Fatalf("Merlin's price of the reported tokens = %v, %v", mc.USD, ok)
	}
	s := gatewayShow(t, e)
	counted := subUSD + mc.USD
	if k := s.Session.Cost; !near(k.OverheadUSD, 0) || !near(k.UncountedUSD, gwReportedUS-mc.USD) || !near(k.ReportedUSD, counted) || k.LowerBound {
		t.Errorf("session cost = %+v, want uncounted %.6f, reported %.6f, exact", k, gwReportedUS-mc.USD, counted)
	}
	c := gatewayCost(t, e)
	if usd, unc, ok := c.row(gwModel); !ok || !near(usd, mc.USD) || !near(unc, gwReportedUS-mc.USD) {
		t.Errorf("row %s = %.6f, uncounted %.6f; want %.6f and %.6f", gwModel, usd, unc, mc.USD, gwReportedUS-mc.USD)
	}
}

// A model of the built-in table is unchanged: Claude Code's figure counts, and what differs
// from Merlin's price of the tokens is the rate difference, not uncounted.
func TestGatewayBuiltinModelDifferenceStaysRateDiff(t *testing.T) {
	// config.json overrides the built-in price of the Claude model: Claude Code's figure still counts
	e, subUSD := gatewayEnv(t, map[string]pricing.Price{"claude-sonnet-5-5": {Input: 1, Output: 1, CacheRead: 1}})
	s := gatewayShow(t, e)
	if s.Digest.Reported == nil || len(s.Digest.Reported.Windows) != 1 {
		t.Fatalf("reported = %+v", s.Digest.Reported)
	}
	if w := s.Digest.Reported.Windows[0]; !near(w.UncountedUSD, gwReportedUS) || w.RateDiffUSD == 0 {
		t.Errorf("window = %+v, want uncounted %.2f (the gateway model only) and a rate difference", w, gwReportedUS)
	}
	if k := s.Session.Cost; !near(k.ReportedUSD, subUSD) || !near(k.UncountedUSD, gwReportedUS) {
		t.Errorf("session cost = %+v, want reported %.6f, uncounted %.2f", k, subUSD, gwReportedUS)
	}
}

// merlin doctor names the unpriced model, what Claude Code priced it at, and how to give it a price.
func TestGatewayDoctorListsUnpricedReportedSpend(t *testing.T) {
	e, _ := gatewayEnv(t, nil)
	out, errs, code := e.run(nil, "doctor")
	if code != 0 {
		t.Fatalf("doctor: code %d\n%s", code, errs)
	}
	for _, want := range []string{gwModel, "Claude Code priced it at $3.00; Merlin does not count that",
		"add a price to config.json (0 if the model is free to you), see docs/pricing.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output lacks %q\n%s", want, out)
		}
	}
	out, errs, code = e.run(nil, "doctor", "--json")
	if code != 0 {
		t.Fatalf("doctor --json: code %d\n%s", code, errs)
	}
	var r struct {
		Unpriced map[string]float64 `json:"unpricedReportedUSD"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || !near(r.Unpriced[gwModel], gwReportedUS) || len(r.Unpriced) != 1 {
		t.Errorf("unpricedReportedUSD = %v (%v)", r.Unpriced, err)
	}
}
