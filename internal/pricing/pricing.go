package pricing

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/terek/merlin/internal/model"
)

//go:embed prices.json
var defaultJSON []byte

// Synthetic is the model name of locally generated messages. It costs nothing.
const Synthetic = "<synthetic>"

// Price is one model's price in USD per million tokens.
type Price struct {
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cacheRead"`
	// Status is "verified" or "assumed" (informational).
	Status string `json:"status,omitempty"`
	Note   string `json:"note,omitempty"`
	// Fast, in an override entry only, sets whether fast mode applies to the model.
	// Absent leaves the table's fastModels list in charge.
	Fast *bool `json:"fast,omitempty"`
	// Long, when set, is the price of a long-context request: one whose input (uncached,
	// cached and written) is more than Long.Above tokens is billed at it in full.
	Long *LongPrice `json:"long,omitempty"`
	// Aliases are other spellings of the model's name that providers use (a dot for a
	// dash, a vendor prefix). An exact table name always wins over an alias; an alias that
	// is another model's name or alias, or repeats the entry's own name, is an error.
	Aliases []string `json:"aliases,omitempty"`
}

// LongPrice is a model's long-context price in USD per million tokens. Cache writes are
// priced from Input with the table's multipliers, as for the normal price.
type LongPrice struct {
	Above     int64   `json:"above"`
	Input     float64 `json:"input"`
	Output    float64 `json:"output"`
	CacheRead float64 `json:"cacheRead"`
}

// tableFile is the shape of the embedded prices.json.
type tableFile struct {
	Unit                   string           `json:"unit,omitempty"`
	CacheWrite5mMultiplier float64          `json:"cacheWrite5mMultiplier"`
	CacheWrite1hMultiplier float64          `json:"cacheWrite1hMultiplier"`
	FastMultiplier         float64          `json:"fastMultiplier"`
	FastModels             []string         `json:"fastModels"`
	FastStatus             string           `json:"fastStatus,omitempty"`
	Models                 map[string]Price `json:"models"`
}

// overrideFile is the shape of a config file: only its "prices" section is read.
// Each entry replaces the table entry of that name or adds a model.
type overrideFile struct {
	Prices map[string]Price `json:"prices"`
}

// Table is an immutable price table. The zero value prices nothing.
type Table struct {
	w5m, w1h, fastMult float64
	models             map[string]Price  // exact names, normalised
	alias              map[string]string // date-stripped name -> exact name
	named              map[string]string // declared alias -> exact name
	fast               map[string]bool
}

var dateSuffix = regexp.MustCompile(`-\d{8}$`)

// Default returns the embedded table.
func Default() *Table {
	t, err := parse(defaultJSON)
	if err != nil {
		panic("pricing: embedded prices.json: " + err.Error())
	}
	return t
}

// Load returns the embedded table with the "prices" section of the JSON file at path
// applied. An empty path or a missing file means no overrides.
func Load(path string) (*Table, error) {
	t := Default()
	if path == "" {
		return t, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pricing: read %s: %w", path, err)
	}
	var o overrideFile
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, fmt.Errorf("pricing: parse %s: %w", path, err)
	}
	t, err = WithOverrides(o.Prices)
	if err != nil {
		return nil, fmt.Errorf("pricing: %s: %w", path, err)
	}
	return t, nil
}

// WithOverrides returns the embedded table with the given entries applied: each replaces
// the table entry of that name or adds a model. It fails on an empty model name or an
// alias that collides with another name; the caller decides whether that is fatal.
func WithOverrides(prices map[string]Price) (*Table, error) {
	t := Default()
	for name, p := range prices {
		name = strip1m(name)
		if name == "" {
			return nil, errors.New("empty model name in prices")
		}
		if p.Fast != nil {
			t.fast[name] = *p.Fast
		}
		p.Fast = nil
		if p.Aliases == nil { // an override that names none keeps the table's aliases
			p.Aliases = t.models[name].Aliases
		}
		t.models[name] = p
	}
	if err := t.reindex(); err != nil {
		return nil, err
	}
	return t, nil
}

func parse(b []byte) (*Table, error) {
	var f tableFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.CacheWrite5mMultiplier <= 0 || f.CacheWrite1hMultiplier <= 0 || f.FastMultiplier <= 0 {
		return nil, errors.New("multipliers must be positive")
	}
	t := &Table{
		w5m: f.CacheWrite5mMultiplier, w1h: f.CacheWrite1hMultiplier, fastMult: f.FastMultiplier,
		models: make(map[string]Price, len(f.Models)),
		fast:   make(map[string]bool, len(f.FastModels)),
	}
	for n, p := range f.Models {
		t.models[n] = p
	}
	for _, n := range f.FastModels {
		t.fast[n] = true
	}
	if err := t.reindex(); err != nil {
		return nil, err
	}
	return t, nil
}

// reindex rebuilds the date-stripped aliases so a table entry stored with a date
// ("claude-haiku-4-5-20251001") is also found without it, and the declared aliases. Exact
// names always win. It fails when a declared alias collides with a model name or with
// another model's alias.
func (t *Table) reindex() error {
	t.alias = make(map[string]string)
	t.named = make(map[string]string)
	names := make([]string, 0, len(t.models))
	for n := range t.models {
		names = append(names, n)
	}
	sort.Strings(names) // a deterministic error message
	for _, n := range names {
		for _, a := range t.models[n].Aliases {
			a = strip1m(a)
			if _, ok := t.models[a]; ok {
				return fmt.Errorf("alias %q of %q is also a model name", a, n)
			}
			if prev, ok := t.named[a]; ok {
				return fmt.Errorf("alias %q is declared by both %q and %q", a, prev, n)
			}
			t.named[a] = n
		}
	}
	for n := range t.models {
		if s := dateSuffix.ReplaceAllString(n, ""); s != n {
			if _, exact := t.models[s]; !exact {
				t.alias[s] = n
			}
		}
	}
	return nil
}

func strip1m(name string) string { return strings.TrimSuffix(strings.TrimSpace(name), "[1m]") }

// Lookup resolves a model name to its table name and price: it strips a "[1m]" suffix,
// then tries the exact name, then the name without a trailing -YYYYMMDD, then a declared
// alias, then a table name stored with a date. Only when all of those find nothing does it
// normalise the name (see normalise) and try them again on the result, so an exact name or
// an alias always wins over a rewrite. ok is false for an unknown model, and for
// Synthetic, which is free rather than priced.
func (t *Table) Lookup(name string) (resolved string, p Price, ok bool) {
	n := strip1m(name)
	if r, p, ok := t.find(n); ok {
		return r, p, true
	}
	if m := normalise(n); m != n {
		return t.find(m)
	}
	return "", Price{}, false
}

// embedded is the built-in table alone, parsed once; it is never modified.
var embedded = sync.OnceValue(Default)

// Builtin reports whether name resolves, by the rules of Lookup, in the embedded table:
// whatever config.json overrides or adds, which only the user's own price covers. Synthetic
// counts, as it is free by design.
func (t *Table) Builtin(name string) bool {
	if strip1m(name) == Synthetic {
		return true
	}
	_, _, ok := embedded().Lookup(name)
	return ok
}

// find runs the lookup steps on an already trimmed name.
func (t *Table) find(n string) (string, Price, bool) {
	if p, ok := t.models[n]; ok {
		return n, p, true
	}
	if s := dateSuffix.ReplaceAllString(n, ""); s != n {
		if p, ok := t.models[s]; ok {
			return s, p, true
		}
	}
	if full, ok := t.named[n]; ok {
		return full, t.models[full], true
	}
	if full, ok := t.alias[n]; ok {
		return full, t.models[full], true
	}
	return "", Price{}, false
}

var (
	openAIName = regexp.MustCompile(`^(gpt-|o\d|codex)`)
	dotBetween = regexp.MustCompile(`(\d)\.(\d)`)
)

// normalise rewrites the spellings that routers (OpenRouter) and other hosts (GitHub
// Copilot) give a model we know. It strips one leading vendor prefix when the rest is
// that vendor's own model ("anthropic/claude-", "openai/gpt-", "openai/o<digit>",
// "openai/codex", "google/gemini-"); any other prefix, and a second segment, are left
// alone. For a claude- name it then turns a dot between two digits into a dash
// ("claude-sonnet-4.6" is "claude-sonnet-4-6"); OpenAI and Gemini names keep their dots.
// The result is a candidate for the ordinary lookup steps, nothing more: it is never
// stored, so it cannot make two table names collide.
func normalise(n string) string {
	if v, rest, ok := strings.Cut(n, "/"); ok {
		switch {
		case v == "anthropic" && strings.HasPrefix(rest, "claude-"),
			v == "openai" && openAIName.MatchString(rest),
			v == "google" && strings.HasPrefix(rest, "gemini-"):
			n = rest
		}
	}
	if strings.HasPrefix(n, "claude-") {
		for { // repeated: "4.5.1" would need two passes, as the matches overlap
			m := dotBetween.ReplaceAllString(n, "$1-$2")
			if m == n {
				break
			}
			n = m
		}
	}
	return n
}

// Models returns a copy of the table's entries by exact name (overrides applied), for
// display. Long-context prices, fast-mode flags and notes are in the entries too.
func (t *Table) Models() map[string]Price {
	out := make(map[string]Price, len(t.models))
	for n, p := range t.models {
		out[n] = p
	}
	return out
}

// Multipliers returns the factors of Input that a 5-minute and a 1-hour cache
// write cost, and the fast-mode multiplier.
func (t *Table) Multipliers() (write5m, write1h, fast float64) {
	return t.w5m, t.w1h, t.fastMult
}

// Cost prices one API message. fast applies the fast-mode multiplier when the model is
// listed for it. ok is false when the model is unknown (the result is then zero and the
// caller must report the model as unpriced); Synthetic returns zero cost with ok true.
// The returned ModelCost carries the tokens as given.
func (t *Table) Cost(name string, tok model.Tokens, fast bool) (model.ModelCost, bool) {
	mc := model.ModelCost{Tokens: tok}
	if strip1m(name) == Synthetic {
		return mc, true
	}
	resolved, p, ok := t.Lookup(name)
	if !ok {
		return model.ModelCost{}, false
	}
	if l := p.Long; l != nil && tok.Input+tok.CacheRead+tok.CacheWrite5m+tok.CacheWrite1h > l.Above {
		p.Input, p.Output, p.CacheRead = l.Input, l.Output, l.CacheRead
	}
	usd := float64(tok.Input)*p.Input +
		float64(tok.Output)*p.Output +
		float64(tok.CacheRead)*p.CacheRead +
		float64(tok.CacheWrite5m)*p.Input*t.w5m +
		float64(tok.CacheWrite1h)*p.Input*t.w1h
	if fast && t.fast[resolved] {
		usd *= t.fastMult
	}
	mc.USD = usd / 1e6
	return mc, true
}

// lookupRules numbers the rules of Lookup and Cost (name normalisation, date and [1m]
// stripping, alias order, long-context and fast-mode arithmetic). A developer bumps it
// whenever one of those rules changes in a way that can give a different price for the
// same table: Version then changes, and every stored digest is rebuilt once.
const lookupRules = 2

// Version is a short fingerprint of everything that decides a price: the effective table
// (embedded prices with the config overrides applied), the cache and fast multipliers, the
// fast-mode models and lookupRules. Digests record it; one built under a different version
// is rebuilt. Informational fields (status, note) are left out, so editing a note does not
// reprice anything. The same inputs give the same string on every run and machine.
func (t *Table) Version() string {
	type entry struct {
		Name                     string
		Input, Output, CacheRead float64
		Long                     *LongPrice
		Aliases                  []string
		Fast                     bool
	}
	names := make([]string, 0, len(t.models))
	for n := range t.models {
		names = append(names, n)
	}
	sort.Strings(names)
	entries := make([]entry, 0, len(names))
	for _, n := range names {
		p := t.models[n]
		al := append([]string(nil), p.Aliases...)
		sort.Strings(al)
		entries = append(entries, entry{n, p.Input, p.Output, p.CacheRead, p.Long, al, t.fast[n]})
	}
	var fast []string // the models fast mode applies to, including any without a table entry
	for n, f := range t.fast {
		if f {
			fast = append(fast, n)
		}
	}
	sort.Strings(fast)
	b, _ := json.Marshal(struct {
		Rules             int
		W5m, W1h, FastMul float64
		Fast              []string
		Models            []entry
	}{lookupRules, t.w5m, t.w1h, t.fastMult, fast, entries})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}
