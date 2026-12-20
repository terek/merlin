package codex

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/terek/merlin/internal/model"
)

// HarnessName is the harness name: the session key prefix and the storage directory.
const HarnessName = "codex"

// branchPos is a stretch of one rollout file on a branch: the records with an ordinal below
// End. End <= 0 is the whole file.
type branchPos struct {
	Rollout string
	End     int64
}

// onBranch reports whether a turn lies on the branch. A turn with no ordinal in a file on the
// branch is on it.
func onBranch(branch []branchPos, tr *turnRec) bool {
	for _, p := range branch {
		if p.Rollout == tr.Rollout {
			return !tr.HasOrdinal || p.End <= 0 || tr.Ordinal < p.End
		}
	}
	return false
}

// fileRef is one rollout of a session tree.
type fileRef struct {
	Path   string
	Thread string // thread id (session_meta.id)
}

// source is one session tree as discovery found it: the Handle the engine hands back to
// Build.
type source struct {
	ID         string // session id: the root thread's id
	ProjectKey string
	Files      []fileRef // the tree's rollouts, sorted by path
	// Bases are the rollout files history_base points at, by rollout id, for every file of
	// the tree and what those point at in turn.
	Bases map[string]string
	// Current is the root thread's current branch: its last file whole, then the part of
	// each file its history_base keeps, until a file without one. nil when a base on the
	// chain is missing: the branch is unknown, and no turn is marked as left behind.
	Current []branchPos
	// ForkSession is the session the root thread forked from (forked_from_id names a thread).
	ForkSession string
	// Missing counts what a fork points at that is not in CODEX_HOME, once per id:
	// "fork/parent_missing" (forked_from_id names a thread with no rollout) and
	// "fork/history_base_missing" (a history_base rollout, or one further down its chain,
	// with no file). The digest reports them in its diagnostics.
	Missing map[string]int64
	// Index is session_index.jsonl when it exists: titles live there.
	Index       string
	Fingerprint []model.SourceFile
	missed      map[string]bool // ids counted in Missing
}

// metaCache keeps the session_meta of every rollout seen: it is the first line of a file
// and never changes, so discovery reads each file's first line once.
type metaCache struct {
	mu sync.Mutex
	m  map[string]cachedMeta
}

type cachedMeta struct {
	size int64
	meta sessionMeta
	src  threadSource
	err  error
}

func (c *metaCache) get(path string, size int64) (sessionMeta, threadSource, error) {
	c.mu.Lock()
	e, ok := c.m[path]
	c.mu.Unlock()
	if ok && size >= e.size && (e.err == nil || size == e.size) {
		return e.meta, e.src, e.err
	}
	m, err := readMeta(path)
	src := parseSource(m.Source)
	if src.Parent == "" {
		src.Parent = m.ParentThreadID
	}
	if src.AgentPath == "" {
		src.AgentPath = m.AgentPath
	}
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]cachedMeta{}
	}
	c.m[path] = cachedMeta{size: size, meta: m, src: src, err: err}
	c.mu.Unlock()
	return m, src, err
}

// scanned is one rollout found by the walk.
type scanned struct {
	path string
	rid  string // rollout id
	info fs.FileInfo
	meta sessionMeta
	src  threadSource
}

// scan walks <home>/sessions and groups the rollouts into session trees.
func (c *metaCache) scan(home string) ([]source, []string, error) {
	root := filepath.Join(home, "sessions")
	var files []scanned
	var warnings []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			warnings = append(warnings, fmt.Sprintf("%s: %v", path, err))
			return nil
		}
		if d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", path, err))
			return nil
		}
		m, src, err := c.get(path, info.Size())
		if err != nil {
			if info.Size() > 0 {
				warnings = append(warnings, err.Error())
			}
			return nil
		}
		files = append(files, scanned{path: path, rid: rolloutID(path, m.ID), info: info, meta: m, src: src})
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })

	// A thread's files must agree on their session tree. Retain the first
	// path when metadata conflicts, as discovery did for duplicate threads.
	byThread := map[string]*scanned{}
	byRollout := map[string]*scanned{} // history_base names a file by its rollout id
	byPath := map[string]*scanned{}
	for i := range files {
		f := &files[i]
		if prev := byThread[f.meta.ID]; prev != nil {
			if sessionOf(prev.meta) != sessionOf(f.meta) {
				warnings = append(warnings, fmt.Sprintf("thread %s has conflicting sessions; ignoring %s, keeping %s", f.meta.ID, f.path, prev.path))
				continue
			}
		} else {
			byThread[f.meta.ID] = f
		}
		byPath[f.path] = f
		if byRollout[f.rid] == nil {
			byRollout[f.rid] = f
		}
	}

	index := filepath.Join(home, "session_index.jsonl")
	indexInfo, indexErr := os.Stat(index)

	trees := map[string]*source{}
	var order []string
	for i := range files {
		f := &files[i]
		if byPath[f.path] == nil {
			continue
		}
		id := sessionOf(f.meta)
		s := trees[id]
		if s == nil {
			s = &source{ID: id}
			trees[id] = s
			order = append(order, id)
		}
		s.Files = append(s.Files, fileRef{Path: f.path, Thread: f.meta.ID})
	}
	out := make([]source, 0, len(order))
	for _, id := range order {
		s := trees[id]
		rootCwd := ""
		var fp []model.SourceFile
		var rootFiles []*scanned
		if root := byThread[id]; root != nil && sessionOf(root.meta) == id {
			rootCwd = root.meta.Cwd
			if from := root.meta.ForkedFromID; from != "" {
				s.ForkSession = from
				if p := byThread[from]; p != nil {
					s.ForkSession = sessionOf(p.meta)
				} else {
					s.miss("fork/parent_missing", from)
				}
			}
		}
		for _, f := range s.Files {
			sc := byPath[f.Path]
			fp = append(fp, sourceFile(f.Path, sc.info))
			if f.Thread == id {
				rootFiles = append(rootFiles, sc)
			}
			// A file that was rolled back into, or forked, reads the part of the file its
			// history_base names that comes before the cut, and that file's base, and so on.
			for hb := sc.meta.HistoryBase; hb != nil; {
				base := byRollout[hb.ThreadID]
				if base == nil {
					s.miss("fork/history_base_missing", hb.ThreadID)
					break
				}
				if _, done := s.Bases[hb.ThreadID]; done {
					break
				}
				if s.Bases == nil {
					s.Bases = map[string]string{}
				}
				s.Bases[hb.ThreadID] = base.path
				fp = append(fp, sourceFile(base.path, base.info))
				hb = base.meta.HistoryBase
			}
		}
		if rootCwd == "" && len(s.Files) > 0 {
			rootCwd = byThread[s.Files[0].Thread].meta.Cwd
		}
		s.Current = currentBranch(rootFiles, byRollout)
		s.ProjectKey = projectKey(rootCwd)
		if indexErr == nil {
			s.Index = index
			fp = append(fp, sourceFile(index, indexInfo))
		}
		sort.Slice(fp, func(i, j int) bool { return fp[i].Path < fp[j].Path })
		s.Fingerprint = dedupe(fp)
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ProjectKey != out[j].ProjectKey {
			return out[i].ProjectKey < out[j].ProjectKey
		}
		return out[i].ID < out[j].ID
	})
	return out, warnings, nil
}

// miss counts a missing id once.
func (s *source) miss(key, id string) {
	if s.missed == nil {
		s.missed = map[string]bool{}
	}
	if s.missed[key+"\x00"+id] {
		return
	}
	s.missed[key+"\x00"+id] = true
	if s.Missing == nil {
		s.Missing = map[string]int64{}
	}
	s.Missing[key]++
}

// currentBranch is the root thread's current branch: its last file whole, then each
// history_base's file up to its cut, until a file without a base. The newest file of a thread
// is the current branch. nil when the chain breaks (a base file is missing, or it loops).
func currentBranch(rootFiles []*scanned, byRollout map[string]*scanned) []branchPos {
	if len(rootFiles) == 0 {
		return nil
	}
	last := rootFiles[len(rootFiles)-1]
	branch := []branchPos{{Rollout: last.rid}}
	seen := map[string]bool{last.rid: true}
	for hb := last.meta.HistoryBase; hb != nil; {
		base := byRollout[hb.ThreadID]
		if base == nil || seen[hb.ThreadID] {
			return nil
		}
		seen[hb.ThreadID] = true
		branch = append(branch, branchPos{Rollout: hb.ThreadID, End: hb.EndOrdinalExclusive})
		hb = base.meta.HistoryBase
	}
	return branch
}

// sessionOf is the session a thread belongs to: the root thread of its tree.
func sessionOf(m sessionMeta) string {
	if m.SessionID != "" {
		return m.SessionID
	}
	return m.ID
}

func sourceFile(path string, info fs.FileInfo) model.SourceFile {
	return model.SourceFile{Path: path, Size: info.Size(), MtimeNs: info.ModTime().UnixNano()}
}

func dedupe(fp []model.SourceFile) []model.SourceFile {
	out := fp[:0]
	for i, f := range fp {
		if i > 0 && f.Path == fp[i-1].Path {
			continue
		}
		out = append(out, f)
	}
	return out
}

// projectKey names a working directory the way Claude Code names its project directories
// (every character other than a letter or a digit becomes '-'), so that the two harnesses'
// keys for one directory agree.
func projectKey(cwd string) string {
	if cwd == "" {
		return "-"
	}
	b := []byte(cwd)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

func sortStrings(s []string) { sort.Strings(s) }
