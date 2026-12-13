package catalog

import (
	"maps"
	"slices"
	"sort"

	"github.com/terek/merlin/internal/model"
)

// List returns the sessions selected by f, newest last activity first, plus the aggregate
// lines for scripted sessions. Scripted (sdk) sessions are never listed individually.
// lv supplies liveness: it fills SessionInfo.State and is needed for f.States.
func (c *Catalog) List(f Filter, lv Liveness) Listing {
	v, _, f := c.prepare(f, false)
	var accountSpend map[*sess]Money
	if f.Account != "" {
		accountSpend = make(map[*sess]Money)
		for _, x := range v.selected(f) {
			m := accountSpend[x.s]
			m.add(x.reported, x.attributed, x.recorded, x.billed)
			m.UncountedUSD += x.uncounted
			m.Compactions.add(x.comp)
			accountSpend[x.s] = m
		}
	}
	var l Listing
	for _, s := range v.sessions {
		if s.d.Kind == model.KindSDK {
			continue
		}
		st := lv.StateOf(s.key, s.d.LastActivityAt)
		if !f.selects(s, st) {
			continue
		}
		in := s.info
		if accountSpend != nil {
			m, hasSpend := accountSpend[s]
			if !hasSpend && !accountMatches(f.Account, s.d.Account) {
				continue
			}
			in.Cost.BestUSD, in.Cost.ReportedUSD, in.Cost.UncountedUSD = m.TotalUSD, m.ReportedUSD, m.UncountedUSD
			in.Cost.RecordedUSD, in.Cost.BilledUSD = m.RecordedUSD, m.BilledUSD
			in.Cost.UncoveredUSD, in.Cost.EstimatedUncoveredUSD = m.AttributedUSD+m.RecordedUSD, 0
			in.Cost.Compactions = m.Compactions
		}
		if lv.known() {
			in.State = st
		}
		l.Sessions = append(l.Sessions, in)
	}
	sort.SliceStable(l.Sessions, func(i, j int) bool {
		a, b := l.Sessions[i], l.Sessions[j]
		if !a.LastActivityAt.Equal(b.LastActivityAt) {
			return a.LastActivityAt.After(b.LastActivityAt)
		}
		if a.Key.Harness != b.Key.Harness {
			return a.Key.Harness < b.Key.Harness
		}
		return a.Key.ID < b.Key.ID
	})
	l.Scripted = v.scripted(f)
	return l
}

// Trees returns the trees of linked sessions that have a member selected by f, newest last
// activity of the tree first (then root harness and id). Each tree holds all its members,
// selected or not; scripted sessions are left out.
func (c *Catalog) Trees(f Filter, lv Liveness) []Tree {
	v, _, f := c.prepare(f, false)
	var out []Tree
	seen := make(map[model.SessionKey]bool)
	for _, s := range v.sessions {
		if s.d.Kind == model.KindSDK || seen[s.info.Root] || !f.selects(s, lv.StateOf(s.key, s.d.LastActivityAt)) {
			continue
		}
		seen[s.info.Root] = true
		fam := v.family(s)
		t := Tree{Root: fam.Root}
		for _, k := range fam.Members {
			m := v.byKey[k]
			if m.d.Kind == model.KindSDK {
				continue
			}
			in := m.info
			if lv.known() {
				in.State = lv.StateOf(k, m.d.LastActivityAt)
			}
			t.Members = append(t.Members, in)
			t.BestUSD += in.Cost.BestUSD
			if in.LastActivityAt.After(t.LastActivityAt) {
				t.LastActivityAt = in.LastActivityAt
			}
		}
		t.Open = t.Members[0].Key
		for _, k := range fam.Leaves {
			if v.byKey[k].d.Kind != model.KindSDK {
				t.Open = k
				break
			}
		}
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.LastActivityAt.Equal(b.LastActivityAt) {
			return a.LastActivityAt.After(b.LastActivityAt)
		}
		if a.Root.Harness != b.Root.Harness {
			return a.Root.Harness < b.Root.Harness
		}
		return a.Root.ID < b.Root.ID
	})
	return out
}

// StateOf returns the liveness of one session.
func (c *Catalog) StateOf(key model.SessionKey, lv Liveness) (State, bool) {
	s, ok := c.view().byKey[key]
	if !ok {
		return "", false
	}
	return lv.StateOf(key, s.d.LastActivityAt), true
}

// States returns the liveness of every listable (not scripted) session.
func (c *Catalog) States(lv Liveness) map[model.SessionKey]State {
	v := c.view()
	out := make(map[model.SessionKey]State, len(v.sessions))
	for _, s := range v.sessions {
		if s.d.Kind != model.KindSDK {
			out[s.key] = lv.StateOf(s.key, s.d.LastActivityAt)
		}
	}
	return out
}

// UnpricedModel is a model with no price among the selected sessions: Merlin cannot count
// what it cost.
type UnpricedModel struct {
	Model string `json:"model"`
	// Sessions is how many of the selected sessions used it.
	Sessions int `json:"sessions"`
	// Messages is how many unpriced messages of the model those sessions own.
	Messages int `json:"messages"`
	// UncountedUSD is what the harness itself reported for the model in those sessions' reported
	// windows (0 when none did, as for Codex): not counted in any total.
	UncountedUSD float64 `json:"uncountedUSD"`
}

// Unpriced lists every model with no price among the sessions selected by f (scripted ones
// included unless f leaves them out), ordered by model name: the models of unpriced messages,
// those a session's diagnostics list, and those its reported windows mark so.
func (c *Catalog) Unpriced(f Filter) []UnpricedModel {
	v, _, f := c.prepare(f, false)
	f.States = nil
	by := map[string]*UnpricedModel{}
	for _, s := range v.sessions {
		if !f.selects(s, "") || !accountMatches(f.Account, s.d.Account) {
			continue
		}
		seen := map[string]bool{}
		note := func(name string, messages int, usd float64) {
			u := by[name]
			if u == nil {
				u = &UnpricedModel{Model: name}
				by[name] = u
			}
			if !seen[name] {
				seen[name] = true
				u.Sessions++
			}
			u.Messages += messages
			u.UncountedUSD += usd
		}
		for _, name := range s.d.Diagnostics.UnpricedModels {
			note(name, 0, 0)
		}
		for _, m := range s.own {
			if m.Unpriced {
				note(m.Model, 1, 0)
			}
		}
		for _, w := range s.windows {
			for name, r := range w.ByModel {
				if r.Unpriced {
					note(name, 0, r.UncountedUSD)
				}
			}
		}
	}
	out := make([]UnpricedModel, 0, len(by))
	for _, name := range slices.Sorted(maps.Keys(by)) {
		out = append(out, *by[name])
	}
	return out
}
