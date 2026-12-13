package digest

import (
	"math"
	"testing"
	"time"

	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/pricing"
)

// A window Claude Code priced with an older Sonnet 5.5 cache-read rate ($0.20 against the
// table's $0.10) has that difference as RateDiffUSD; the haiku line it reports with no
// message, cache writes split as the messages split them and fast-mode calls are priced
// as Merlin would, so they add nothing.
func TestRateDiffs(t *testing.T) {
	t0 := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	win := func(from, to int, total float64, by map[string]model.ReportedModel) model.ReportedWindow {
		return model.ReportedWindow{From: at(from), To: at(to), TotalUSD: total, ByModel: by}
	}
	const sonnet, haiku = "claude-sonnet-5-5", "claude-haiku-4-5-20251001"
	d := &model.SessionDigest{
		Reported: &model.Reported{Windows: []model.ReportedWindow{
			// 1000 in, 500 out, 1M cache read at the old rate: 0.002 + 0.005 + 0.2
			win(0, 10, 0.20715, map[string]model.ReportedModel{
				sonnet: {InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 1_000_000, USD: 0.207},
				haiku:  {InputTokens: 100, OutputTokens: 10, USD: 0.00015},
			}),
			// cache writes: the messages' 300 1h tokens at 1h, the other 3700 at 5m
			win(20, 30, 0.01045, map[string]model.ReportedModel{sonnet: {CacheCreationTokens: 4000, USD: 0.01045}}),
			// a fast-mode call costs twice the standard rates
			win(40, 50, 0.014, map[string]model.ReportedModel{sonnet: {InputTokens: 1000, OutputTokens: 500, USD: 0.014}}),
		}},
		Messages: []model.Message{
			{ID: "m1", At: at(5), Model: sonnet, Tokens: model.Tokens{Input: 1000, Output: 500, CacheRead: 900_000}, USD: 0.097},
			{ID: "m2", At: at(25), Model: sonnet, Tokens: model.Tokens{CacheWrite5m: 100, CacheWrite1h: 300}, USD: 0.00145},
			{ID: "m3", At: at(45), Model: sonnet, Tokens: model.Tokens{Input: 1000, Output: 500}, USD: 0.014, Fast: true},
		},
	}
	rateDiffs(d, pricing.Default())
	for i, want := range []float64{0.1, 0, 0} {
		if got := d.Reported.Windows[i].RateDiffUSD; math.Abs(got-want) > 1e-9 {
			t.Errorf("window %d: rate diff %v, want %v", i, got, want)
		}
	}
}

// costOnly is a Pricer without Builtin: every model it prices counts as built-in.
type costOnly struct{ t *pricing.Table }

func (c costOnly) Cost(name string, tok model.Tokens, fast bool) (model.ModelCost, bool) {
	return c.t.Cost(name, tok, fast)
}

// What Claude Code reports for a model decides by Merlin's price of it: a built-in model's
// difference is a rate difference, a model priced only in config.json counts Merlin's price
// and leaves the rest uncounted, and a model with no price leaves all of it uncounted.
func TestRateDiffsUncounted(t *testing.T) {
	t0 := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	const sonnet, mine, gateway = "claude-sonnet-5-5", "my-model", "gateway-model-x"
	// 1M in, 1M out of "my-model" at $1 and $2 is $3 for Merlin; Claude Code says $10
	tbl, err := pricing.WithOverrides(map[string]pricing.Price{mine: {Input: 1, Output: 2}})
	if err != nil {
		t.Fatal(err)
	}
	build := func() *model.SessionDigest {
		return &model.SessionDigest{Reported: &model.Reported{
			TotalUSD: 25.2,
			ByModel: map[string]model.ReportedModel{
				sonnet:  {InputTokens: 1_000_000, USD: 12.2},
				mine:    {InputTokens: 1_000_000, OutputTokens: 1_000_000, USD: 10},
				gateway: {InputTokens: 1000, USD: 3},
			},
			Windows: []model.ReportedWindow{{From: t0, To: t0.Add(time.Hour), TotalUSD: 25.2, ByModel: map[string]model.ReportedModel{
				sonnet:  {InputTokens: 1_000_000, USD: 12.2},
				mine:    {InputTokens: 1_000_000, OutputTokens: 1_000_000, USD: 10},
				gateway: {InputTokens: 1000, USD: 3},
			}}},
		}}
	}
	check := func(t *testing.T, d *model.SessionDigest, rate, uncounted float64, mineUnc, gwUnc float64, gwUnpriced bool) {
		t.Helper()
		w := d.Reported.Windows[0]
		if math.Abs(w.RateDiffUSD-rate) > 1e-9 || math.Abs(w.UncountedUSD-uncounted) > 1e-9 {
			t.Errorf("window: rate diff %v, uncounted %v; want %v, %v", w.RateDiffUSD, w.UncountedUSD, rate, uncounted)
		}
		if math.Abs(d.Reported.UncountedUSD-uncounted) > 1e-9 {
			t.Errorf("session uncounted %v, want %v", d.Reported.UncountedUSD, uncounted)
		}
		if s := w.ByModel[sonnet]; s.UncountedUSD != 0 || s.Unpriced {
			t.Errorf("built-in model: %+v, want nothing uncounted", s)
		}
		if m := w.ByModel[mine]; math.Abs(m.UncountedUSD-mineUnc) > 1e-9 || m.Unpriced {
			t.Errorf("config-priced model: %+v, want uncounted %v", m, mineUnc)
		}
		if g := w.ByModel[gateway]; math.Abs(g.UncountedUSD-gwUnc) > 1e-9 || g.Unpriced != gwUnpriced {
			t.Errorf("gateway model: %+v, want uncounted %v, unpriced %v", g, gwUnc, gwUnpriced)
		}
	}

	d := build()
	rateDiffs(d, tbl)
	// sonnet: 12.2 - 3 (built-in $3 per M input) = 9.2 rate diff; mine: 10 - 3 = 7 uncounted; gateway: 3 uncounted
	std, _ := tbl.Cost(sonnet, model.Tokens{Input: 1_000_000}, false)
	check(t, d, 12.2-std.USD, 7+3, 7, 3, true)
	if m := d.Reported.ByModel[mine]; math.Abs(m.UncountedUSD-7) > 1e-9 {
		t.Errorf("session by-model: %+v, want 7 uncounted", m)
	}
	if g := d.Reported.ByModel[gateway]; !g.Unpriced || g.UncountedUSD != 3 {
		t.Errorf("session by-model: %+v, want 3 uncounted, unpriced", g)
	}

	// a pricer that cannot tell built-in from config-only counts every priced model as built-in
	d = build()
	rateDiffs(d, costOnly{tbl})
	check(t, d, 12.2-std.USD+7, 3, 0, 3, true)
}
