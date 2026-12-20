package catalog

import (
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/terek/merlin/internal/model"
)

// sess is one indexed session and the figures derived for it.
type sess struct {
	d        *model.SessionDigest
	idx      int
	key      model.SessionKey
	project  string
	explicit []int // sessions its markers name as sources (same harness, known)
	dupMsgs  bool  // the digest lists a message id twice
	ids      map[string]struct{}

	own     []*model.Message // messages this session owns, in digest order
	windows []model.ReportedWindow
	parent  int // index of the parent session, -1 for none
	kids    []int
	info    SessionInfo
}

// fact is the smallest unit of spend: one session, one minute (and so one local day and hour), one model.
type fact struct {
	s          *sess
	day, model string
	account    string
	depth      int8  // context band of the call (depth0k...), depthNone for overhead
	hour       int8  // local clock hour 0-23 of the message; -1 when the fact has no day
	minute     int64 // the message's UTC minute (Unix seconds / 60, rounded down); meaningful only when day != ""
	reported   float64
	uncounted  float64         // reported spend left out of every total, under the reported model's name; nothing else set
	attributed float64         // outside every window, recomputed; excludes recorded
	recorded   float64         // outside every window, the harness's own figure
	billed     float64         // part of recorded the provider charged
	comp       CompactionTally // compaction calls; nothing else set on such a fact
	// cls and ag split the fact's total spend (reported + attributed + recorded) over the price
	// classes and over the main thread and the agents (spendsplit.go).
	cls classSplit
	ag  agentSplit
}

// view is the derived state of a catalog. It is immutable once built.
type view struct {
	loc      *time.Location
	sessions []*sess // ordered by (harness, id): the order never depends on load order
	byKey    map[model.SessionKey]*sess
	facts    []fact

	turnHolders map[string][]int32 // prompt uuid -> sessions holding the turn
	turnOwner   map[string]int32   // only for uuids held by more than one session
	compHolders map[string][]int32
	compOwner   map[string]int32
	limitOwner  map[string]int32 // limit reading uuid (scoped by harness) -> the owning session, when several hold it

	ev map[pairKey]int8 // cache of evidence()

	spawnTurn map[int]int // child session index -> the parent's turn of the call that spawned it (-1: none)

	diag Diagnostics

	id  uint64                                    // unique across catalogs, in build order
	src map[model.SessionKey]*model.SessionDigest // the digests it was built from (a private copy)
}

// older orders sessions for ownership: earliest startedAt, then earliest lastActivityAt,
// then smallest id. A missing time sorts last.
func older(a, b *sess) bool {
	if c := cmpTime(a.d.StartedAt, b.d.StartedAt); c != 0 {
		return c < 0
	}
	if c := cmpTime(a.d.LastActivityAt, b.d.LastActivityAt); c != 0 {
		return c < 0
	}
	if a.d.ID != b.d.ID {
		return a.d.ID < b.d.ID
	}
	return a.d.Harness < b.d.Harness
}

func cmpTime(a, b time.Time) int {
	switch {
	case a.IsZero() && b.IsZero():
		return 0
	case a.IsZero():
		return 1
	case b.IsZero():
		return -1
	}
	return a.Compare(b)
}

// names reports whether x's explicit markers name y as a source.
func (x *sess) names(y *sess) bool { return slices.Contains(x.explicit, y.idx) }

// idSet returns the message ids of s, built on first use.
func (s *sess) idSet() map[string]struct{} {
	if s.ids == nil {
		s.ids = make(map[string]struct{}, len(s.d.Messages))
		for i := range s.d.Messages {
			if id := s.d.Messages[i].ID; id != "" {
				s.ids[id] = struct{}{}
			}
		}
	}
	return s.ids
}

// evidence looks for proof, in the messages, of which of two sessions is the parent of the
// other. A copy is a snapshot: a child holds only messages its parent had at copy time,
// and whatever it adds comes later. So let T be the time of the latest message the two
// share; a side with own (unshared) messages earlier than T, subagent messages included,
// cannot be the copy. Returns -1 if a is the parent, +1 if b is, 0 for no signal (neither
// side or both sides have such messages, or nothing is shared).
func (v *view) evidence(a, b *sess) int {
	if a.idx > b.idx {
		return -v.evidence(b, a)
	}
	k := pairKey{int32(a.idx), int32(b.idx)}
	if r, ok := v.ev[k]; ok {
		return int(r)
	}
	ia, ib := a.idSet(), b.idSet()
	var t time.Time
	for i := range a.d.Messages {
		m := &a.d.Messages[i]
		if _, ok := ib[m.ID]; ok && m.ID != "" && m.At.After(t) {
			t = m.At
		}
	}
	early := func(x *sess, other map[string]struct{}) bool {
		for i := range x.d.Messages {
			m := &x.d.Messages[i]
			if _, shared := other[m.ID]; !shared && m.ID != "" && !m.At.IsZero() && m.At.Before(t) {
				return true
			}
		}
		return false
	}
	r := int8(0)
	if !t.IsZero() {
		ea, eb := early(a, ib), early(b, ia)
		switch {
		case ea && !eb:
			r = -1
		case eb && !ea:
			r = 1
		}
	}
	v.ev[k] = r
	return int(r)
}

// before reports whether a is the parent side of the pair: explicit markers decide, then
// the earlier startedAt, then the message evidence, then last activity, then id.
func (v *view) before(a, b *sess) bool {
	if b.names(a) {
		return true
	}
	if a.names(b) {
		return false
	}
	if c := cmpTime(a.d.StartedAt, b.d.StartedAt); c != 0 {
		return c < 0
	}
	if e := v.evidence(a, b); e != 0 {
		return e < 0
	}
	return older(a, b)
}

// pick chooses the owner among sessions holding the same thing (a message, a turn, a
// window): the one that is not a child of any other holder, by the pairwise rule in
// before. If that is not unique (inconsistent markers), the plain order decides.
func (v *view) pick(set []int32) int {
	best, n := -1, 0
	for _, i := range set {
		x := v.sessions[i]
		child := false
		for _, j := range set {
			if i != j && v.before(v.sessions[j], x) {
				child = true
				break
			}
		}
		if !child {
			best = int(i)
			n++
		}
	}
	if n == 1 {
		return best
	}
	best = -1
	for _, i := range set {
		if best < 0 || older(v.sessions[i], v.sessions[best]) {
			best = int(i)
		}
	}
	return best
}

func projectOf(d *model.SessionDigest) string {
	switch {
	case d.Project != "":
		return d.Project
	case d.Cwd != "":
		return d.Cwd
	}
	return d.ProjectKey
}

type pairKey [2]int32 // a < b

type pairCount struct{ msgs, turns int }

func build(digests map[model.SessionKey]*model.SessionDigest, loc *time.Location) *view {
	v := &view{loc: loc, byKey: make(map[model.SessionKey]*sess, len(digests)), ev: make(map[pairKey]int8)}

	for _, d := range digests {
		if d.Error != "" {
			v.diag.Stubs++
			continue
		}
		v.sessions = append(v.sessions, &sess{d: d, key: d.Key(), project: projectOf(d), parent: -1})
	}
	sort.Slice(v.sessions, func(i, j int) bool {
		a, b := v.sessions[i].key, v.sessions[j].key
		if a.Harness != b.Harness {
			return a.Harness < b.Harness
		}
		return a.ID < b.ID
	})
	for i, s := range v.sessions {
		s.idx = i
		v.byKey[s.key] = s
	}
	v.diag.Sessions = len(v.sessions)

	v.resolveMarkers()
	pairs := make(map[pairKey]*pairCount)
	v.ownMessages(pairs)
	v.holdTurns(pairs)
	v.holdCompactions()
	v.holdLimits()
	v.lineage(pairs)
	v.ownWindows() // needs the families
	v.costs()
	v.fill()
	return v
}

// resolveMarkers turns the explicit lineage markers of each digest into session indexes.
func (v *view) resolveMarkers() {
	for _, s := range v.sessions {
		add := func(id string) {
			if id == "" || id == s.key.ID {
				return
			}
			if p, ok := v.byKey[model.SessionKey{Harness: s.key.Harness, ID: id}]; ok && !slices.Contains(s.explicit, p.idx) {
				s.explicit = append(s.explicit, p.idx)
			}
		}
		if f := s.d.Lineage.ForkedFrom; f != nil {
			add(f.SessionID)
		}
		for _, id := range s.d.Lineage.InheritedFrom {
			add(id)
		}
	}
}

// ownMessages decides who bills each message id and fills each session's owned messages
// and inherited totals. A message id found in several sessions is billed by exactly one.
func (v *view) ownMessages(pairs map[pairKey]*pairCount) {
	holders := make(map[string][]int32)
	for _, s := range v.sessions {
		for k := range s.d.Messages {
			id := s.d.Messages[k].ID
			if id == "" {
				continue
			}
			id = scoped(s.key.Harness, id)
			h := holders[id]
			if n := len(h); n > 0 && h[n-1] == int32(s.idx) {
				s.dupMsgs = true
				continue
			}
			holders[id] = append(h, int32(s.idx))
		}
	}
	v.diag.Messages = len(holders)

	owner := make(map[string]int32)
	for id, h := range holders {
		if len(h) < 2 {
			continue
		}
		v.diag.SharedMessages++
		owner[id] = int32(v.pick(h))
		for a := 0; a < len(h); a++ {
			for b := a + 1; b < len(h); b++ {
				pc := pairs[pairKey{h[a], h[b]}]
				if pc == nil {
					pc = &pairCount{}
					pairs[pairKey{h[a], h[b]}] = pc
				}
				pc.msgs++
			}
		}
	}

	for _, s := range v.sessions {
		var seen map[string]struct{}
		if s.dupMsgs {
			seen = make(map[string]struct{})
		}
		inh := make(map[int32]*Inherited)
		for k := range s.d.Messages {
			m := &s.d.Messages[k]
			if m.ID != "" {
				if seen != nil {
					if _, dup := seen[m.ID]; dup {
						continue
					}
					seen[m.ID] = struct{}{}
				}
				if o, shared := owner[scoped(s.key.Harness, m.ID)]; shared && int(o) != s.idx {
					in := inh[o]
					if in == nil {
						in = &Inherited{From: v.sessions[o].key}
						inh[o] = in
					}
					in.USD += m.USD
					in.Messages++
					s.info.Cost.InheritedUSD += m.USD
					s.info.Cost.InheritedMessages++
					continue
				}
			}
			s.own = append(s.own, m)
		}
		for _, in := range inh {
			s.info.Cost.InheritedFrom = append(s.info.Cost.InheritedFrom, *in)
		}
		sort.Slice(s.info.Cost.InheritedFrom, func(i, j int) bool {
			a, b := s.info.Cost.InheritedFrom[i].From, s.info.Cost.InheritedFrom[j].From
			if a.Harness != b.Harness {
				return a.Harness < b.Harness
			}
			return a.ID < b.ID
		})
	}
}

// sessionWindows returns the reported windows of a digest ordered by start, with
// duplicate starts collapsed to the larger total. A digest that carries a reported total
// but no windows is read as one window spanning the whole session.
func sessionWindows(d *model.SessionDigest) []model.ReportedWindow {
	r := d.Reported
	if r == nil {
		return nil
	}
	ws := slices.Clone(r.Windows)
	if len(ws) == 0 {
		if r.TotalUSD == 0 {
			return nil
		}
		ws = []model.ReportedWindow{{From: d.StartedAt, To: d.LastActivityAt, TotalUSD: r.TotalUSD, UncountedUSD: r.UncountedUSD, ByModel: r.ByModel}}
	}
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].From.Before(ws[j].From) })
	out := ws[:0]
	for _, w := range ws {
		if n := len(out); n > 0 && out[n-1].From.UnixMilli() == w.From.UnixMilli() {
			if w.TotalUSD > out[n-1].TotalUSD {
				out[n-1] = w
			}
			continue
		}
		out = append(out, w)
	}
	return out
}

// ownWindows decides which session keeps each reported window. Two linked sessions (same
// family) that carry a window with the same start share one process run's counter; it
// counts once, for the owner. Unrelated sessions that happen to start a run at the same
// instant each keep their own window.
func (v *view) ownWindows() {
	type wkey struct {
		root int
		from int64
	}
	root := func(s *sess) int {
		for s.parent >= 0 {
			s = v.sessions[s.parent]
		}
		return s.idx
	}
	starts := make(map[wkey][]int32)
	all := make([][]model.ReportedWindow, len(v.sessions))
	for _, s := range v.sessions {
		all[s.idx] = sessionWindows(s.d)
		r := root(s)
		for _, w := range all[s.idx] {
			k := wkey{r, w.From.UnixMilli()}
			starts[k] = append(starts[k], int32(s.idx))
		}
	}
	owner := make(map[wkey]int)
	for k, h := range starts {
		if len(h) > 1 {
			v.diag.SharedWindows++
			owner[k] = v.pick(h)
		}
	}
	for _, s := range v.sessions {
		r := root(s)
		for _, w := range all[s.idx] {
			if o, shared := owner[wkey{r, w.From.UnixMilli()}]; shared && o != s.idx {
				continue
			}
			s.windows = append(s.windows, w)
		}
	}
}

// holdTurns records which sessions hold each prompt uuid, who owns a shared turn, and how
// many turns each pair of sessions share.
func (v *view) holdTurns(pairs map[pairKey]*pairCount) {
	v.turnHolders = make(map[string][]int32)
	for _, s := range v.sessions {
		for k := range s.d.Turns {
			id := s.d.Turns[k].UUID
			if id == "" {
				continue
			}
			id = scoped(s.key.Harness, id)
			h := v.turnHolders[id]
			if n := len(h); n > 0 && h[n-1] == int32(s.idx) {
				continue
			}
			v.turnHolders[id] = append(h, int32(s.idx))
		}
	}
	v.turnOwner = make(map[string]int32)
	for id, h := range v.turnHolders {
		if len(h) < 2 {
			continue
		}
		v.turnOwner[id] = int32(v.pick(h))
		for a := 0; a < len(h); a++ {
			for b := a + 1; b < len(h); b++ {
				pc := pairs[pairKey{h[a], h[b]}]
				if pc == nil {
					pc = &pairCount{}
					pairs[pairKey{h[a], h[b]}] = pc
				}
				pc.turns++
			}
		}
	}
}

// scoped keys an id by harness: two harnesses never share a message id or a prompt uuid,
// whatever the ids look like.
func scoped(harness, id string) string { return harness + "\x00" + id }

// compactionKey identifies a compaction across sessions that copied it.
func compactionKey(harness string, c *model.Compaction) string {
	if c.At.IsZero() {
		return ""
	}
	h := fnv.New64a()
	h.Write([]byte(c.Summary))
	return harness + "\x00" + strconv.FormatInt(c.At.UnixNano(), 36) + "/" + strconv.FormatUint(h.Sum64(), 36)
}

func (v *view) holdCompactions() {
	v.compHolders = make(map[string][]int32)
	for _, s := range v.sessions {
		for k := range s.d.Compactions {
			key := compactionKey(s.key.Harness, &s.d.Compactions[k])
			if key == "" {
				continue
			}
			h := v.compHolders[key]
			if n := len(h); n > 0 && h[n-1] == int32(s.idx) {
				continue
			}
			v.compHolders[key] = append(h, int32(s.idx))
		}
	}
	v.compOwner = make(map[string]int32)
	for key, h := range v.compHolders {
		if len(h) > 1 {
			v.compOwner[key] = int32(v.pick(h))
		}
	}
}

// holdLimits finds the limit readings with a record uuid that more than one session of a
// harness holds (a fork's file repeats the refusals of its source) and picks the owner.
func (v *view) holdLimits() {
	holders := make(map[string][]int32)
	for _, s := range v.sessions {
		for _, r := range s.d.Limits {
			if r.UUID == "" {
				continue
			}
			key := scoped(s.key.Harness, r.UUID)
			h := holders[key]
			if n := len(h); n > 0 && h[n-1] == int32(s.idx) {
				continue
			}
			holders[key] = append(h, int32(s.idx))
		}
	}
	v.limitOwner = make(map[string]int32)
	for key, h := range holders {
		if len(h) > 1 {
			v.limitOwner[key] = int32(v.pick(h))
		}
	}
}

func (v *view) hour(t time.Time) int8 {
	if t.IsZero() {
		return -1
	}
	return int8(t.In(v.loc).Hour())
}

// minuteOf is the UTC minute a time falls in, as whole minutes since the Unix epoch.
func minuteOf(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	u := t.Unix()
	m := u / 60
	if u%60 < 0 {
		m--
	}
	return m
}

func (v *view) day(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(v.loc).Format(time.DateOnly)
}

// covered returns the index of the window that contains t, or -1.
func covered(ws []model.ReportedWindow, t time.Time) int {
	if t.IsZero() {
		return -1
	}
	for i, w := range ws {
		if inWindow(w, t) {
			return i
		}
	}
	return -1
}

func inWindow(w model.ReportedWindow, t time.Time) bool {
	return !t.IsZero() && !t.Before(w.From.Add(-coverSlack)) && !t.After(w.To.Add(coverSlack))
}

type dayAmount struct {
	day    string
	hour   int8
	minute int64
	usd    float64
}

// costs computes every session's cost figures and its facts.
//
// bestCost is the one place that defines a session's best cost: the reported total of the
// windows the session owns, plus the attributed cost of the messages it owns that lie
// outside every one of those windows and the estimated output those of them that are
// truncated are missing. Adjust here if the definition changes; the rollups
// are built from the same numbers, so they follow.
func (v *view) costs() {
	for _, s := range v.sessions {
		c := &s.info.Cost
		c.Windows = make([]WindowCost, len(s.windows))
		for wi, w := range s.windows {
			c.Windows[wi].ReportedWindow = w
		}

		type key struct {
			day, model string
			account    string
			hour       int8
			minute     int64
			cov        bool
			depth      int8
		}
		var order []key
		sums := make(map[key]float64)
		recSums, billSums := make(map[key]float64), make(map[key]float64)
		clsSums, agSums := make(map[key]*classSplit), make(map[key]*agentSplit)
		perWin := make([][]dayAmount, len(s.windows))
		coveredBy := make([]float64, len(s.windows))
		estBy := make([]float64, len(s.windows))
		c.UnrecordedAgents = int(s.d.Cost.UnrecordedAgents)
		var priced, recorded, billed int // owned messages with a price, and of those the harness's own figure
		for _, m := range s.own {
			wi := covered(s.windows, m.At)
			k := key{v.day(m.At), m.Model, messageAccount(s, m), v.hour(m.At), minuteOf(m.At), wi >= 0, callDepth(m.Tokens)}
			if _, ok := sums[k]; !ok {
				order = append(order, k)
			}
			sums[k] += m.USD
			if clsSums[k] == nil {
				clsSums[k], agSums[k] = new(classSplit), new(agentSplit)
			}
			shares, shareSum := classShares(m.Model, m.Tokens, m.Fast)
			clsSums[k].addScaled(m.USD, shares, shareSum)
			if m.AgentID == "" {
				agSums[k][AgentMain] += m.USD
			} else {
				agSums[k][AgentSub] += m.USD
			}
			c.OwnUSD += m.USD
			if m.Truncated {
				c.TruncatedMessages++
			}
			if m.Unpriced {
				c.UnpricedMessages++
				c.LowerBound = true
			} else {
				priced++
				if m.Recorded {
					recorded++
					if m.Billed {
						billed++
					}
					if wi < 0 {
						c.RecordedUSD += m.USD
						recSums[k] += m.USD
						if m.Billed {
							c.BilledUSD += m.USD
							billSums[k] += m.USD
						}
					}
				}
			}
			if wi < 0 {
				c.UncoveredUSD += m.USD
				c.EstimatedUncoveredUSD += m.EstimatedUSD
				sums[k] += m.EstimatedUSD
				clsSums[k][ClassOutput] += m.EstimatedUSD // the output tokens the message is missing
				if m.AgentID == "" {
					agSums[k][AgentMain] += m.EstimatedUSD
				} else {
					agSums[k][AgentSub] += m.EstimatedUSD
				}
				continue
			}
			c.CoveredUSD += m.USD
			coveredBy[wi] += m.USD
			estBy[wi] += m.EstimatedUSD
			days := perWin[wi]
			if n := len(days); n > 0 && days[n-1].day == k.day && days[n-1].hour == k.hour && days[n-1].minute == k.minute {
				days[n-1].usd += m.USD
			} else {
				j := slices.IndexFunc(days, func(a dayAmount) bool { return a.day == k.day && a.hour == k.hour && a.minute == k.minute })
				if j < 0 {
					perWin[wi] = append(days, dayAmount{k.day, k.hour, k.minute, m.USD})
				} else {
					days[j].usd += m.USD
				}
			}
		}
		c.OwnMessages = len(s.own)
		// Compaction calls: the session's own (a copied compaction belongs to the session
		// that made it) and its agents'. Only estimates: a recorded call (MessageID) is a
		// message, already in the totals.
		addCall := func(cp *model.Compaction) {
			if cp.Call == nil || cp.MessageID != "" {
				return
			}
			t := tally(cp.Call, covered(s.windows, cp.At) >= 0)
			c.Compactions.add(t)
			v.facts = append(v.facts, fact{s: s, account: s.d.Account, day: v.day(cp.At), hour: v.hour(cp.At), minute: minuteOf(cp.At), model: cp.Call.Model, comp: t, depth: compactionDepth(cp.Call)})
		}
		for k := range s.d.Compactions {
			cp := &s.d.Compactions[k]
			if key := compactionKey(s.key.Harness, cp); key != "" {
				if o, shared := v.compOwner[key]; shared && int(o) != s.idx {
					continue
				}
			}
			addCall(cp)
		}
		for k := range s.d.Agents {
			for j := range s.d.Agents[k].Compactions {
				addCall(&s.d.Agents[k].Compactions[j])
			}
		}
		for _, k := range order {
			f := fact{s: s, account: k.account, day: k.day, hour: k.hour, minute: k.minute, model: k.model, depth: k.depth, cls: *clsSums[k], ag: *agSums[k]}
			if k.cov {
				f.reported = sums[k]
			} else {
				f.recorded, f.billed = recSums[k], billSums[k]
				f.attributed = sums[k] - f.recorded
			}
			v.facts = append(v.facts, f)
		}
		for wi, w := range s.windows {
			c.ReportedUSD += w.TotalUSD - w.UncountedUSD
			c.UncountedUSD += w.UncountedUSD
			for _, name := range slices.Sorted(maps.Keys(w.ByModel)) {
				r := w.ByModel[name]
				if r.Unpriced && r.USD > 0 {
					c.LowerBound = true
				}
				if r.UncountedUSD != 0 {
					v.spreadWindow(s, w, perWin[wi], coveredBy[wi], name, r.UncountedUSD, true)
				}
			}
			// a window the messages explain to the last cent leaves float noise, not overhead
			over := math.Round((w.TotalUSD-w.UncountedUSD-coveredBy[wi])*1e9) / 1e9
			c.Windows[wi].CoveredUSD, c.Windows[wi].OverheadUSD = coveredBy[wi], over
			c.RateDiffUSD += w.RateDiffUSD
			// Inside a window the estimates explain part of the overhead, never more of it
			// than the rate difference leaves: past that they are scaled down.
			if e := estBy[wi]; e > 0 {
				capped := min(e, max(over-w.RateDiffUSD, 0))
				c.Windows[wi].EstimatedUSD = capped
				if capped < e {
					scale := capped / e
					c.Windows[wi].EstimateScale = &scale
				}
				c.EstimatedCoveredUSD += capped
			}
			if over != 0 {
				v.spreadWindow(s, w, perWin[wi], coveredBy[wi], OverheadModel, over, false)
			}
		}
		over := math.Round((c.ReportedUSD-c.CoveredUSD)*1e9) / 1e9
		if over < 0 {
			if over < -1e-9 {
				v.diag.OverheadClamped++
			}
			over = 0
		}
		c.OverheadUSD = over
		c.BestUSD = bestCost(c)
		switch {
		case len(s.windows) == 0 && hasWorkWithoutMessages(s.d):
			c.Flag = CostUnknown
			v.diag.SessionsUnknown++
		case len(s.windows) == 0:
			c.Flag = CostEstimated
			if priced > 0 && recorded == priced {
				c.Flag = CostRecorded
				if billed == recorded && c.UnpricedMessages == 0 {
					c.Flag = CostBilled
				}
			}
			v.diag.SessionsEstimate++
		case c.UncoveredUSD > 0:
			c.Flag = CostPartial
			v.diag.SessionsUncover++
		default:
			c.Flag = CostExact
		}
		v.diag.ReportedUSD += c.ReportedUSD
		v.diag.CoveredUSD += c.CoveredUSD
		v.diag.BestUSD += c.BestUSD
		if s.d.Kind == model.KindSDK {
			v.diag.Scripted++
		}
	}
}

// spreadWindow adds the facts of an amount of a reported window that no message explains:
// the window's overhead (model OverheadModel, counted in the total) or the uncounted part of
// a reported model's figure (under that model's name, in no total). Over the window's days,
// hours and minutes in proportion to their covered spend so that they add up to the amount;
// a window with no covered spend takes it at its end. Only the counted amount is split by
// price class and by agent.
func (v *view) spreadWindow(s *sess, w model.ReportedWindow, days []dayAmount, coveredUSD float64, name string, amount float64, uncounted bool) {
	add := func(day string, hour int8, minute int64, a float64, shares classSplit, shareSum float64) {
		f := fact{s: s, account: s.d.Account, day: day, hour: hour, minute: minute, model: name, depth: depthNone}
		if uncounted {
			f.uncounted = a
		} else {
			f.reported = a
			f.cls.addScaled(a, shares, shareSum)
			f.ag[AgentUnsplit] = a
		}
		v.facts = append(v.facts, f)
	}
	var shares classSplit
	var shareSum float64
	if !uncounted {
		shares, shareSum = windowShares(w)
	}
	if coveredUSD > 0 {
		// Spread the amount over the window's days in proportion to the covered spend of
		// each day, so the days add up to the window's total.
		for _, d := range days {
			add(d.day, d.hour, d.minute, amount*d.usd/coveredUSD, shares, shareSum)
		}
		return
	}
	at := w.To
	if at.IsZero() {
		at = w.From
	}
	add(v.day(at), v.hour(at), minuteOf(at), amount, shares, shareSum)
}

// compactionDepth is the band of a compaction call's context, none when it has no token count.
func compactionDepth(c *model.CompactionCall) int8 {
	if c.InputTokens <= 0 {
		return depthNone
	}
	return depthBand(c.InputTokens)
}

// hasWorkWithoutMessages reports a session that billed no message yet shows work: a turn
// or an agent with a final text or tool calls. Its cost is unknown, not zero.
func hasWorkWithoutMessages(d *model.SessionDigest) bool {
	if len(d.Messages) > 0 {
		return false
	}
	for i := range d.Turns {
		if d.Turns[i].FinalText != "" || d.Turns[i].ToolCalls > 0 {
			return true
		}
	}
	for i := range d.Agents {
		if d.Agents[i].FinalText != "" || d.Agents[i].ToolCalls > 0 {
			return true
		}
	}
	return false
}

// bestCost is the best cost of a session: the reported total of its windows plus the
// attributed and estimated cost of the owned messages outside every window.
func bestCost(c *SessionCost) float64 {
	return c.ReportedUSD + c.UncoveredUSD + c.EstimatedUncoveredUSD
}

// EstimateScale is the share of the EstimatedUSD of a message at t that the session's cost
// counts: below 1 inside a window whose overhead caps its estimates, else 1.
func (c *SessionCost) EstimateScale(t time.Time) float64 {
	for _, w := range c.Windows {
		if inWindow(w.ReportedWindow, t) {
			if w.EstimateScale != nil {
				return *w.EstimateScale
			}
			return 1
		}
	}
	return 1
}
