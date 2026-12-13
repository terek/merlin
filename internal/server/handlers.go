package server

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/terek/merlin/internal/catalog"
	"github.com/terek/merlin/internal/model"
	"github.com/terek/merlin/internal/repos"
)

// summarize turns the catalog's view of a session into the summary the API shows.
func summarize(cat *catalog.Catalog, in catalog.SessionInfo, state catalog.State) SessionSummary {
	s := SessionSummary{
		Key: in.Key, Project: in.Project, ProjectKey: in.ProjectKey, Cwd: in.Cwd, Branch: in.Branch,
		Title: in.Title, Name: in.Name, Kind: in.Kind, StartedAt: in.StartedAt,
		LastActivityAt: in.LastActivityAt, EndState: in.EndState, SourceMissing: in.SourceMissing,
		State: state, Turns: in.Turns,
		Cost: CostBrief{BestUSD: in.Cost.BestUSD, Flag: in.Cost.Flag, ReportedUSD: in.Cost.ReportedUSD,
			UncoveredUSD: in.Cost.UncoveredUSD, OverheadUSD: in.Cost.OverheadUSD, InheritedUSD: in.Cost.InheritedUSD,
			LowerBound: in.Cost.LowerBound, TruncatedMessages: in.Cost.TruncatedMessages,
			UnpricedMessages: in.Cost.UnpricedMessages, UnrecordedAgents: in.Cost.UnrecordedAgents},
		Lineage: LineageBrief{Children: len(in.Children), Root: in.Root, Leaf: in.Leaf,
			InheritedTurns: len(in.InheritedTurns), FirstOwnTurn: in.FirstOwnTurn},
	}
	if in.Parent != nil {
		p := in.Parent.Parent
		s.Lineage.Parent, s.Lineage.ParentKind = &p, in.Parent.Kind
	}
	if p, ok := cat.Places(in.Key); ok {
		s.Repo, s.Checkout, s.Remote = p.Repo, p.Checkout, p.Remote
		for _, b := range p.Beads {
			s.Beads = append(s.Beads, BeadBrief{ID: b.ID, Title: b.Title, Status: b.Status, Root: b.Root})
		}
	}
	if d, ok := cat.Digest(in.Key); ok {
		s.HumanTurns = int(d.Stats.HumanTurns)
		s.LastPrompt = lastPrompt(d)
		s.Recap = lastRecap(d)
		s.PRs = d.PRs
		for i := range d.Agents {
			if d.Agents[i].Kind != model.AgentCompact {
				s.Agents++
			}
		}
	}
	return s
}

func (a *API) handleProjects(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	out := ProjectList{Projects: []ProjectSummary{}}
	// One project per directory: the harnesses' project files for it are merged (they come
	// ordered by harness, so the first harness names the project's key).
	byDir := map[string]int{}
	for _, pf := range cat.ProjectFiles() {
		dir := pf.Project
		if dir == "" {
			dir = pf.Harness + "/" + pf.ProjectKey
		}
		i, ok := byDir[dir]
		if !ok {
			i = len(out.Projects)
			byDir[dir] = i
			out.Projects = append(out.Projects, ProjectSummary{Harness: pf.Harness, ProjectKey: pf.ProjectKey, Project: pf.Project})
		}
		p := &out.Projects[i]
		p.Harnesses = append(p.Harnesses, pf.Harness)
		p.Sessions += len(pf.Sessions)
		for _, s := range pf.Sessions {
			p.Cost.ReportedUSD += s.Cost.ReportedUSD
			p.Cost.AttributedUSD += s.Cost.UncoveredUSD - s.Cost.RecordedUSD
			p.Cost.RecordedUSD += s.Cost.RecordedUSD
			p.Cost.BilledUSD += s.Cost.BilledUSD
			p.Cost.TotalUSD += s.Cost.BestUSD
			if s.Cost.Flag == catalog.CostUnknown {
				p.UnknownSessions++
			}
			if s.Cost.LowerBound {
				p.UnpricedMessages += s.Cost.UnpricedMessages
			}
			p.UnrecordedAgents += s.Cost.UnrecordedAgents
			if s.LastActivityAt.After(p.LastActivityAt) {
				p.LastActivityAt = s.LastActivityAt
			}
		}
		for _, l := range pf.Scripted {
			p.ScriptedRuns += l.Count
			p.RefusedRuns += l.Refused
			p.Cost.ReportedUSD += l.ReportedUSD
			p.Cost.AttributedUSD += l.AttributedUSD
			p.Cost.RecordedUSD += l.RecordedUSD
			p.Cost.BilledUSD += l.BilledUSD
			p.Cost.TotalUSD += l.TotalUSD
		}
	}
	sort.SliceStable(out.Projects, func(i, j int) bool {
		return out.Projects[i].LastActivityAt.After(out.Projects[j].LastActivityAt)
	})
	a.json(w, http.StatusOK, out)
}

func (a *API) handleRepos(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	a.json(w, http.StatusOK, RepoList{Repos: cat.Repos(catalog.Filter{})})
}

// groupKeys are the values of by= on GET /api/groups: four location keys, four bead keys.
var groupKeys = []catalog.GroupBy{catalog.GroupDir, catalog.GroupCheckout, catalog.GroupRepo, catalog.GroupRemote,
	catalog.GroupBeadDatabase, catalog.GroupPrefix, catalog.GroupFamily, catalog.GroupBead}

func (a *API) handleGroups(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	by := catalog.GroupBy(q.Get("by"))
	if !slices.Contains(groupKeys, by) {
		names := make([]string, len(groupKeys))
		for i, k := range groupKeys {
			names[i] = string(k)
		}
		a.badParam(w, "by=%q: use %s or %s", by, strings.Join(names[:len(names)-1], ", "), names[len(names)-1])
		return
	}
	f, err := a.filter(q)
	if err != nil {
		a.paramError(w, err)
		return
	}
	groups, err := cat.Groups(by, f)
	if err != nil {
		a.paramError(w, err)
		return
	}
	if groups == nil {
		groups = []catalog.Group{}
	}
	a.json(w, http.StatusOK, GroupList{Groups: groups})
}

func (a *API) handleBeads(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	f := catalog.Filter{Repo: r.URL.Query().Get("repo")}
	a.json(w, http.StatusOK, BeadList{Prefixes: cat.Prefixes(f), Families: cat.Families(f), Databases: cat.BeadDatabases()})
}

// handleBead serves GET /api/beads/{id}: one bead with its family, sessions and timeline.
func (a *API) handleBead(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	id := r.PathValue("id")
	b, ok := cat.Bead(id)
	if !ok {
		a.fail(w, http.StatusNotFound, CodeNotFound, fmt.Sprintf("no such bead: %s", id))
		return
	}
	a.json(w, http.StatusOK, b)
}

func (a *API) handleSessions(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	cat = cat.Snapshot() // one view for List, Trees and every summary
	q := r.URL.Query()
	f, err := a.filter(q)
	if err == nil {
		f.States, err = parseStates(q)
	}
	var limit int
	if err == nil {
		limit, err = parseLimit(q, defaultLimit)
	}
	var cur *cursor
	if s := q.Get("cursor"); err == nil && s != "" {
		var c cursor
		if c, err = parseCursor(s); err == nil {
			cur = &c
		}
	}
	by := q.Get("by")
	if err == nil && by != "" && by != "session" && by != "tree" {
		a.badParam(w, "by=%q: use session or tree", by)
		return
	}
	if err != nil {
		a.paramError(w, err)
		return
	}

	lv := a.liveness()
	if by == "tree" {
		a.json(w, http.StatusOK, treePage(cat, f, lv, cur, limit))
		return
	}
	l := cat.List(f, lv)
	out := SessionList{Sessions: []SessionSummary{}, Total: len(l.Sessions), Scripted: []catalog.ScriptedLine{}}
	rest := l.Sessions
	if cur != nil {
		i := sort.Search(len(rest), func(i int) bool { return cur.follows(rest[i].LastActivityAt, rest[i].Key) })
		rest = rest[i:]
	} else if l.Scripted != nil {
		out.Scripted = l.Scripted
	}
	if len(rest) > limit {
		rest = rest[:limit]
		last := rest[limit-1]
		out.NextCursor = cursor{at: last.LastActivityAt, key: last.Key}.encode()
	}
	for _, in := range rest {
		out.Sessions = append(out.Sessions, summarize(cat, in, in.State))
	}
	a.json(w, http.StatusOK, out)
}

// treePage is one page of GET /api/sessions?by=tree. The cursor holds the last tree's
// activity and root.
func treePage(cat *catalog.Catalog, f catalog.Filter, lv catalog.Liveness, cur *cursor, limit int) TreeList {
	trees := cat.Trees(f, lv)
	out := TreeList{Trees: []TreeSummary{}, Total: len(trees), Scripted: []catalog.ScriptedLine{}}
	for _, t := range trees {
		out.Sessions += len(t.Members)
	}
	rest := trees
	if cur != nil {
		i := sort.Search(len(rest), func(i int) bool { return cur.follows(rest[i].LastActivityAt, rest[i].Root) })
		rest = rest[i:]
	} else if s := cat.List(f, lv).Scripted; s != nil {
		out.Scripted = s
	}
	if len(rest) > limit {
		rest = rest[:limit]
		last := rest[limit-1]
		out.NextCursor = cursor{at: last.LastActivityAt, key: last.Root}.encode()
	}
	for _, t := range rest {
		ts := TreeSummary{Root: t.Root, Open: t.Open, LastActivityAt: t.LastActivityAt, BestUSD: t.BestUSD,
			Sessions: make([]SessionSummary, 0, len(t.Members))}
		for _, in := range t.Members {
			ts.Sessions = append(ts.Sessions, summarize(cat, in, in.State))
		}
		out.Trees = append(out.Trees, ts)
	}
	return out
}

// resolve finds the session a path names: an exact id, else a unique id prefix among the
// listed (non-scripted) sessions. On failure it has answered.
func (a *API) resolve(w http.ResponseWriter, cat *catalog.Catalog, harness, id string) (model.SessionKey, bool) {
	id = strings.ToLower(id)
	exact := model.SessionKey{Harness: harness, ID: id}
	if _, ok := cat.Session(exact); ok {
		return exact, true
	}
	var matches []catalog.SessionInfo
	for _, in := range cat.List(catalog.Filter{Harness: harness}, catalog.Liveness{}).Sessions {
		if strings.HasPrefix(strings.ToLower(in.Key.ID), id) {
			matches = append(matches, in)
		}
	}
	switch len(matches) {
	case 0:
		a.fail(w, http.StatusNotFound, CodeNotFound, "no session "+harness+"/"+id)
		return exact, false
	case 1:
		return matches[0].Key, true
	}
	e := ErrorInfo{Code: CodeAmbiguousID, Message: "the id prefix matches several sessions; give more characters"}
	for i, in := range matches {
		if i == 20 {
			break
		}
		e.Candidates = append(e.Candidates, Candidate{Key: in.Key, Title: in.Title, Project: in.Project, LastActivityAt: in.LastActivityAt})
	}
	a.failWith(w, http.StatusConflict, e)
	return exact, false
}

func (a *API) handleSession(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	withMessages := false
	switch v := r.URL.Query().Get("messages"); v {
	case "", "0", "false":
	case "1", "true":
		withMessages = true
	default:
		a.badParam(w, "messages=%q: use 1 or 0", v)
		return
	}
	cat = cat.Snapshot()
	key, ok := a.resolve(w, cat, r.PathValue("harness"), r.PathValue("id"))
	if !ok {
		return
	}
	in, ok := cat.Session(key)
	d, ok2 := cat.Digest(key)
	if !ok || !ok2 {
		a.fail(w, http.StatusNotFound, CodeNotFound, "no session "+key.String())
		return
	}
	lv := a.liveness()
	state := lv.StateOf(key, in.LastActivityAt)

	out := SessionDetail{
		Summary:      summarize(cat, in, state),
		Cost:         in.Cost,
		MessageCount: len(d.Messages),
		Lineage: SessionLineage{Parent: in.Parent, Children: in.Children, Root: in.Root, Leaf: in.Leaf,
			InheritedTurns: in.InheritedTurns, FirstOwnTurn: in.FirstOwnTurn},
	}
	if out.Lineage.Children == nil {
		out.Lineage.Children = []catalog.Link{}
	}
	if out.Lineage.InheritedTurns == nil {
		out.Lineage.InheritedTurns = []int{}
	}
	out.Family = a.family(cat, key, lv)
	out.Places, _ = cat.Places(key)
	dc := *d
	if !withMessages {
		dc.Messages = nil
	} else {
		dc.Messages = scaleEstimates(d.Messages, &in.Cost)
	}
	out.Digest = &dc
	a.json(w, http.StatusOK, out)
}

// scaleEstimates gives each message the share of its EstimatedUSD that the session's cost
// counts, so that the messages add up to its figures. msgs is shared and never modified: a
// copy is returned when anything changes.
func scaleEstimates(msgs []model.Message, c *catalog.SessionCost) []model.Message {
	var out []model.Message
	for i, m := range msgs {
		if m.EstimatedUSD == 0 {
			continue
		}
		if f := c.EstimateScale(m.At); f != 1 {
			if out == nil {
				out = slices.Clone(msgs)
			}
			out[i].EstimatedUSD = m.EstimatedUSD * f
		}
	}
	if out == nil {
		return msgs
	}
	return out
}

func (a *API) family(cat *catalog.Catalog, key model.SessionKey, lv catalog.Liveness) SessionFamily {
	fam, ok := cat.Family(key)
	out := SessionFamily{Root: key, Members: []FamilyMember{}, Leaves: []model.SessionKey{}}
	if !ok {
		return out
	}
	out.Root = fam.Root
	if fam.Leaves != nil {
		out.Leaves = fam.Leaves
	}
	for _, k := range fam.Members {
		in, ok := cat.Session(k)
		if !ok {
			continue
		}
		m := FamilyMember{Key: k, Title: in.Title, Kind: in.Kind, StartedAt: in.StartedAt,
			LastActivityAt: in.LastActivityAt, State: lv.StateOf(k, in.LastActivityAt), Leaf: in.Leaf,
			Turns: in.Turns, BestUSD: in.Cost.BestUSD, LowerBound: in.Cost.LowerBound,
			UnpricedMessages: in.Cost.UnpricedMessages, UnrecordedAgents: in.Cost.UnrecordedAgents}
		if in.Parent != nil {
			p := in.Parent.Parent
			m.Parent = &p
		}
		out.Members = append(out.Members, m)
	}
	return out
}

func (a *API) handleSearch(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	if query == "" {
		a.badParam(w, "q is required")
		return
	}
	f, err := a.filter(q)
	var limit int
	if err == nil {
		limit, err = parseLimit(q, defaultLimit)
	}
	if err != nil {
		a.paramError(w, err)
		return
	}
	hits := cat.Search(query, catalog.SearchOptions{Filter: f, Limit: limit + 1})
	out := SearchResult{Query: query, Hits: hits}
	if len(hits) > limit {
		out.Hits, out.Truncated = hits[:limit], true
	}
	if out.Hits == nil {
		out.Hits = []catalog.Hit{}
	}
	a.json(w, http.StatusOK, out)
}

// dayOf is the local date of t.
func (a *API) dayOf(t time.Time) string { return t.In(a.loc()).Format(dayLayout) }

// costDims are the dimensions of GET /api/cost.
var costDims = map[string]catalog.Dim{"project": catalog.ByProject, "day": catalog.ByDay, "hour": catalog.ByHour, "model": catalog.ByModel,
	"kind": catalog.ByKind, "repo": catalog.ByRepo, "branch": catalog.ByBranch, "bead": catalog.ByBead,
	"family": catalog.ByFamily, "checkout": catalog.ByCheckout, "remote": catalog.ByRemote,
	"dir":   catalog.ByDir, // the folder, not the start directory
	"class": catalog.ByClass, "agent": catalog.ByAgent, "depth": catalog.ByDepth}

// maxHourDays is the longest range of local days by=hour answers.
const maxHourDays = 14

// unsplitKey is the row of spend no token (by=class) or message (by=agent) explains.
const unsplitKey = "(unsplit)"

// depthRank orders the rows of by=depth by band, (overhead) last.
func depthRank(key string) int {
	i := slices.Index(catalog.DepthNames[:], key)
	if i == 0 {
		return len(catalog.DepthNames)
	}
	return i
}

// rowKey is the value of a rollup row along the named dimension.
func rowKey(dim string, r catalog.Row) string { return r.Key(costDims[dim]) }

func (a *API) handleCost(w http.ResponseWriter, r *http.Request) {
	cat := a.cat(w)
	if cat == nil {
		return
	}
	q := r.URL.Query()
	by := q.Get("by")
	if by == "" {
		by = "project"
	}
	split := q.Get("split")
	dim, isDim := costDims[by]
	if !isDim && by != "session" {
		a.badParam(w, "by=%q: use project, dir, day, hour, model, kind, class, agent, depth, repo, checkout, remote, branch, bead, family or session", by)
		return
	}
	var splitDim catalog.Dim
	if split != "" {
		sd, ok := costDims[split]
		switch {
		case !ok || split != "project" && split != "model" && split != "kind" && split != "class" && split != "agent" && split != "depth":
			a.badParam(w, "split=%q: use project, model, kind, class, agent or depth", split)
			return
		case by == "session":
			a.badParam(w, "split cannot be combined with by=session")
			return
		case split == by || sd == dim && isDim:
			a.badParam(w, "split=%q must differ from by", split)
			return
		}
		splitDim = sd
	}
	since, until, err := a.timeRange(q)
	if err != nil {
		a.paramError(w, err)
		return
	}
	if by == "hour" {
		if since.IsZero() || until.IsZero() {
			a.badParam(w, "by=hour needs since and until, at most %d local days apart", maxHourDays)
			return
		}
		first := time.Date(since.In(a.loc()).Year(), since.In(a.loc()).Month(), since.In(a.loc()).Day(), 12, 0, 0, 0, a.loc())
		last := until.Add(-time.Nanosecond).In(a.loc())
		lastDay := time.Date(last.Year(), last.Month(), last.Day(), 12, 0, 0, 0, a.loc())
		if days := int(lastDay.Sub(first).Round(24*time.Hour)/(24*time.Hour)) + 1; days > maxHourDays {
			a.badParam(w, "by=hour covers at most %d local days; since..until spans %d", maxHourDays, days)
			return
		}
	}
	defLimit := 0
	if by == "session" {
		defLimit = 100
	}
	limit := defLimit
	if q.Get("limit") != "" {
		if limit, err = parseLimit(q, 0); err != nil {
			a.paramError(w, err)
			return
		}
	}

	f, err := groupFilter(q)
	if err != nil {
		a.paramError(w, err)
		return
	}
	if err := a.scope(cat, q, &f); err != nil {
		a.paramError(w, err)
		return
	}
	if h := q.Get("harness"); h != "" {
		if !a.knownHarness(cat, h) {
			a.badParam(w, "harness=%q: not a known harness (see /api/harnesses)", h)
			return
		}
		f.Harness = h
	}
	out := CostTable{By: by, Split: split, Project: f.Project, Rows: []CostRow{}}
	if !since.IsZero() {
		out.Since = &since
	}
	if !until.IsZero() {
		out.Until = &until
	}
	if by == "session" {
		f.Since, f.Until = since, until
	} else {
		// Spend is bucketed by local day, so the range is a range of days.
		if !since.IsZero() {
			f.DayFrom = a.dayOf(since)
			f.Since = since.In(a.loc())
			y, m, d := f.Since.Date()
			f.Since = time.Date(y, m, d, 0, 0, 0, 0, a.loc())
		}
		if !until.IsZero() {
			f.DayTo = a.dayOf(until.Add(-time.Nanosecond))
		}
		// A bound given as an instant cuts the spend exactly (to the minute); a date keeps the
		// local day range above.
		if isInstant(q.Get("since")) {
			f.From = since
		}
		if isInstant(q.Get("until")) {
			f.To = until
		}
	}
	listing := cat.List(f, catalog.Liveness{})

	if by == "session" {
		for _, in := range listing.Sessions {
			c := in.Cost
			out.Rows = append(out.Rows, CostRow{Key: in.Key.ID, Label: in.Title, Sessions: 1, Flag: c.Flag,
				LowerBound: c.LowerBound, TruncatedMessages: c.TruncatedMessages, UnpricedMessages: c.UnpricedMessages,
				UnrecordedAgents: c.UnrecordedAgents, Harness: in.Key.Harness, Project: in.Project, LastActivityAt: in.LastActivityAt,
				Money: c.Money()})
		}
		perProject := map[string]*CostRow{}
		var order []string
		for _, s := range listing.Scripted {
			row := perProject[s.Project]
			if row == nil {
				row = &CostRow{Key: "scripted:" + s.Project, Label: "scripted runs", Project: s.Project}
				perProject[s.Project] = row
				order = append(order, s.Project)
			}
			row.Sessions += s.Count
			row.TotalUSD += s.TotalUSD
			row.ReportedUSD += s.ReportedUSD
			row.AttributedUSD += s.AttributedUSD
			row.RecordedUSD += s.RecordedUSD
			row.BilledUSD += s.BilledUSD
			row.UncountedUSD += s.UncountedUSD
		}
		for _, p := range order {
			out.Rows = append(out.Rows, *perProject[p])
		}
		for _, row := range out.Rows {
			out.Total.TotalUSD += row.TotalUSD
			out.Total.ReportedUSD += row.ReportedUSD
			out.Total.AttributedUSD += row.AttributedUSD
			out.Total.RecordedUSD += row.RecordedUSD
			out.Total.BilledUSD += row.BilledUSD
			out.Total.UncountedUSD += row.UncountedUSD
			out.Sessions += row.Sessions
		}
	} else {
		var parts map[string][]CostPart
		if split != "" {
			parts = map[string][]CostPart{}
			for _, r := range cat.Rollup(f, dim, splitDim) {
				outer := rowKey(by, r)
				parts[outer] = append(parts[outer], CostPart{Key: rowKey(split, r), Money: r.Money})
			}
			for _, ps := range parts {
				sort.SliceStable(ps, func(i, j int) bool {
					if split == "depth" {
						return depthRank(ps[i].Key) < depthRank(ps[j].Key)
					}
					if u, v := ps[i].Key == unsplitKey, ps[j].Key == unsplitKey; u != v {
						return v
					}
					if ps[i].TotalUSD != ps[j].TotalUSD {
						return ps[i].TotalUSD > ps[j].TotalUSD
					}
					return ps[i].Key < ps[j].Key
				})
			}
		}
		for _, r := range cat.Rollup(f, dim) {
			row := CostRow{Sessions: r.Sessions, UnrecordedAgents: r.UnrecordedAgents, Money: r.Money, Split: parts[rowKey(by, r)]}
			switch by {
			case "project":
				row.Key = r.Project
			case "day":
				row.Key = r.Day
			case "hour":
				row.Key = r.Hour
			case "model":
				row.Key = r.Model
				if r.Model == catalog.OverheadModel {
					row.Label = "overhead: reported, in no transcript"
				}
			case "class":
				row.Key = r.Class
			case "agent":
				row.Key = r.Agent
			case "depth":
				row.Key = r.Depth
				if r.Depth == catalog.OverheadDepth {
					row.Label = "overhead: reported, in no transcript"
				}
			case "kind":
				row.Key = r.Kind
				if r.Kind == string(model.KindSDK) {
					row.Label = "sdk (scripted runs)"
				}
			default:
				row.Key, row.Label = groupLabel(cat, by, r.Key(dim))
			}
			out.Rows = append(out.Rows, row)
		}
		if all := cat.Rollup(f); len(all) > 0 {
			out.Total, out.Sessions = all[0].Money, all[0].Sessions
		}
	}

	if by == "depth" {
		sort.SliceStable(out.Rows, func(i, j int) bool { return depthRank(out.Rows[i].Key) < depthRank(out.Rows[j].Key) })
	} else if by == "day" || by == "hour" {
		sort.SliceStable(out.Rows, func(i, j int) bool { return out.Rows[i].Key < out.Rows[j].Key })
	} else {
		sort.SliceStable(out.Rows, func(i, j int) bool {
			if u, v := out.Rows[i].Key == unsplitKey, out.Rows[j].Key == unsplitKey; u != v {
				return v // (unsplit) is last whatever it cost
			}
			if out.Rows[i].TotalUSD != out.Rows[j].TotalUSD {
				return out.Rows[i].TotalUSD > out.Rows[j].TotalUSD
			}
			return out.Rows[i].Key < out.Rows[j].Key
		})
	}
	if limit > 0 && len(out.Rows) > limit {
		out.Rows, out.Truncated = out.Rows[:limit], true
	}
	for _, in := range listing.Sessions {
		switch in.Cost.Flag {
		case catalog.CostExact:
			out.Backing.Exact++
		case catalog.CostPartial:
			out.Backing.Partial++
		case catalog.CostRecorded:
			out.Backing.Recorded++
		case catalog.CostBilled:
			out.Backing.Billed++
		case catalog.CostUnknown:
			out.Backing.Unknown++
		default:
			out.Backing.Estimated++
		}
		if in.Cost.LowerBound {
			out.Backing.LowerBound++
		}
		out.Backing.UnrecordedAgents += in.Cost.UnrecordedAgents
	}
	for _, s := range listing.Scripted {
		out.Backing.ScriptedRuns += s.Count
		out.Backing.RefusedRuns += s.Refused
	}
	out.Unpriced = cat.Unpriced(f)
	a.json(w, http.StatusOK, out)
}

// groupLabel names a cost row of a grouping dimension (dir, repo, checkout, remote, branch,
// bead, family). A repository key is a git common dir: its name is repos.Name, never its base.
func groupLabel(cat *catalog.Catalog, by, key string) (string, string) {
	switch by {
	case "dir":
		if key == "" {
			return key, "no directory"
		}
		return key, filepath.Base(key)
	case "checkout":
		if key == catalog.NoCheckout {
			return key, "no checkout"
		}
		return key, filepath.Base(key)
	case "remote":
		if key == catalog.NoRemote {
			return key, "no remote"
		}
		return key, key
	case "repo":
		if key == catalog.NoRepo {
			return key, "no repository"
		}
		return key, repos.Name(key)
	case "branch":
		repo, branch := catalog.SplitBranchKey(key)
		switch {
		case repo == catalog.NoRepo && branch == catalog.NoBranch:
			return key, "no repository or branch"
		case branch == catalog.NoBranch:
			return key, repos.Name(repo) + " · no branch"
		case repo == catalog.NoRepo:
			return key, branch
		}
		return key, repos.Name(repo) + " · " + branch
	}
	if key == catalog.NoBead {
		return key, "no bead"
	}
	if b, ok := cat.Bead(key); ok {
		return key, b.Title
	}
	return key, ""
}

// previewRunes is the length, in runes, of the texts a summary shows.
const previewRunes = 300

// Preview collapses runs of whitespace to one space, trims, and cuts the text to 300
// runes (at a rune boundary). It reports whether it cut.
func Preview(s string) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= previewRunes {
		return s, false
	}
	n := 0
	for i := range s {
		if n == previewRunes {
			return s[:i], true
		}
		n++
	}
	return s, false
}

// lastPrompt picks the last thing a person typed: a human turn's prompt, or a message
// typed while a turn was running. Turns that were not abandoned come first; among those the
// latest wins.
func lastPrompt(d *model.SessionDigest) *PromptPreview {
	var best *PromptPreview
	bestAbandoned := true
	consider := func(t *model.Turn, at time.Time, text string) {
		if best != nil && t.Abandoned && !bestAbandoned {
			return
		}
		text, cut := Preview(text)
		best = &PromptPreview{Turn: t.Index, At: at, Text: text, Truncated: cut}
		bestAbandoned = t.Abandoned
	}
	for i := range d.Turns {
		t := &d.Turns[i]
		if t.Origin == model.OriginHuman {
			consider(t, t.StartedAt, t.UserText)
		}
		for k := range t.Queued {
			if q := &t.Queued[k]; q.Origin == model.OriginHuman && strings.TrimSpace(q.Text) != "" {
				consider(t, q.At, q.Text)
			}
		}
	}
	return best
}

func lastRecap(d *model.SessionDigest) *RecapPreview {
	if len(d.Recaps) == 0 {
		return nil
	}
	r := d.Recaps[len(d.Recaps)-1]
	text, cut := Preview(r.Text)
	return &RecapPreview{At: r.At, Text: text, Truncated: cut}
}
