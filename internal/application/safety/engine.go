// Package safety applies content policies to the text of requests and
// responses, and manages the policies.
//
// An [Engine] is a compiled policy. A [Guard] applies the engines of one
// direction of a request: to a whole text, to the texts of a JSON body, or
// through a [Filter] to a text that arrives in pieces. None of them keeps,
// returns or logs the text that matched.
package safety

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/comb"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/safety"
)

// ErrBlocked reports a text that a policy blocks.
var ErrBlocked = errors.New("blocked by a content policy")

// Engine is a policy ready to scan. It is safe for concurrent use.
type Engine struct {
	policy safety.Policy
	rules  []rule
}

type rule struct {
	name   string
	action safety.Action
	// find appends the matches in a text, and open is where the last
	// could begin that more text may complete.
	find func(dst []safety.Span, text string) []safety.Span
	open func(text string) int
	// context is how much of the text before a match decides about it, in
	// characters.
	context int
}

// Compile prepares a policy.
func Compile(p safety.Policy) (*Engine, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	e := &Engine{policy: p}
	for _, l := range p.WordLists {
		r, err := words(l)
		if err != nil {
			return nil, err
		}
		e.rules = append(e.rules, r)
	}
	for _, name := range safety.Detectors {
		if action, ok := p.Detectors[name]; ok {
			e.rules = append(e.rules, rule{name: name, action: action, context: 1,
				find: func(dst []safety.Span, text string) []safety.Span { return safety.Detect(dst, name, text) },
				open: func(text string) int { return safety.Open(name, text) }})
		}
	}
	return e, nil
}

func words(l safety.WordList) (rule, error) {
	list := comb.List{Allow: l.Allow, Words: make([]comb.Word, len(l.Words))}
	longest := 0
	for i, w := range l.Words {
		list.Words[i] = comb.Word{Text: w}
	}
	for _, w := range slices.Concat(l.Words, l.Allow) {
		longest = max(longest, utf8.RuneCountInString(w))
	}
	m, err := comb.New(list, comb.Options{WholeWords: l.WholeWords})
	if errors.Is(err, comb.ErrEmptyWord) {
		return rule{}, domain.Invalid("word_lists.words", "list "+l.Name+" has a word of punctuation or spaces only")
	}
	if err != nil {
		return rule{}, err
	}
	// A folded character may come from two, such as a kana and its mark.
	longest *= 2
	return rule{name: safety.RuleWordsPrefix + l.Name, action: l.Action, context: longest,
		find: func(dst []safety.Span, text string) []safety.Span {
			for _, hit := range m.Find(text) {
				dst = append(dst, safety.Span{Start: hit.Start, End: hit.End})
			}
			return dst
		},
		open: func(text string) int { return lastRunes(text, longest) }}, nil
}

// lastRunes returns where the last n characters of text begin that are no
// separators, which matching skips.
func lastRunes(text string, n int) int {
	i := len(text)
	for n > 0 && i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		i -= size
		if !comb.IsSeparator(r) {
			n--
		}
	}
	return i
}

// Policy returns the policy the engine was made from.
func (e *Engine) Policy() safety.Policy { return e.policy }

// Checks reports whether the engine checks a stage at all.
func (e *Engine) Checks(stage string) bool {
	if e.policy.Disabled {
		return false
	}
	if stage == safety.StageResponse {
		return e.policy.CheckResponse && len(e.rules) > 0
	}
	return e.policy.CheckRequest
}

// Guard applies the policies of one direction of one request and counts
// what they find. A nil Guard checks nothing. It is not safe for
// concurrent use.
type Guard struct {
	stage    string
	rules    []guardRule
	findings []safety.Finding
	hits     []hit
	spans    []safety.Span
}

type guardRule struct {
	rule
	policy string
}

type hit struct {
	safety.Span
	rule int
}

// NewGuard returns a guard of a stage, nil when no engine checks it with
// a rule.
func NewGuard(stage string, engines []*Engine) *Guard {
	g := &Guard{stage: stage}
	for _, e := range engines {
		if !e.Checks(stage) {
			continue
		}
		for _, r := range e.rules {
			g.rules = append(g.rules, guardRule{r, e.policy.Name})
		}
	}
	if len(g.rules) == 0 {
		return nil
	}
	return g
}

// Findings returns what the guard found so far.
func (g *Guard) Findings() []safety.Finding {
	if g == nil {
		return nil
	}
	return slices.Clone(g.findings)
}

func (g *Guard) count(rule int) {
	r := g.rules[rule]
	for i := range g.findings {
		if f := &g.findings[i]; f.Policy == r.policy && f.Rule == r.name {
			f.Count++
			return
		}
	}
	g.findings = append(g.findings, safety.Finding{Policy: r.policy, Rule: r.name, Stage: g.stage, Action: r.action, Count: 1})
}

// scan finds the matches of every rule in text, in order.
func (g *Guard) scan(text string) []hit {
	g.hits = g.hits[:0]
	for i, r := range g.rules {
		g.spans = r.find(g.spans[:0], text)
		for _, s := range g.spans {
			g.hits = append(g.hits, hit{s, i})
		}
	}
	slices.SortFunc(g.hits, func(a, b hit) int { return cmp.Or(a.Start-b.Start, b.End-a.End, a.rule-b.rule) })
	return g.hits
}

// apply counts hits and returns text from offset from with the masked
// ones replaced, or ErrBlocked. The hits lie in text and are in order.
func (g *Guard) apply(text string, from int, hits []hit) (string, error) {
	blocked, masked := false, false
	for _, h := range hits {
		g.count(h.rule)
		blocked = blocked || g.rules[h.rule].action == safety.ActionBlock
		masked = masked || g.rules[h.rule].action == safety.ActionMask
	}
	if blocked {
		return "", ErrBlocked
	}
	if !masked {
		return text[from:], nil
	}
	var b strings.Builder
	at := from
	for _, h := range hits {
		if g.rules[h.rule].action != safety.ActionMask || h.End <= at {
			continue
		}
		start := max(h.Start, at)
		b.WriteString(text[at:start])
		// As many asterisks as characters, so that the offsets of
		// citations stay right.
		for range utf8.RuneCountInString(text[start:h.End]) {
			b.WriteByte('*')
		}
		at = h.End
	}
	b.WriteString(text[at:])
	return b.String(), nil
}

// Text checks a whole text and returns it with the masked matches
// replaced, or ErrBlocked.
func (g *Guard) Text(text string) (string, error) {
	if g == nil || text == "" {
		return text, nil
	}
	hits := g.scan(text)
	if len(hits) == 0 {
		return text, nil
	}
	return g.apply(text, 0, hits)
}

// maxHeld bounds the text a filter holds back. A match longer than this
// is decided on what is there.
const maxHeld = 16 << 10

// Filter checks a text that arrives in pieces. It passes on everything up
// to where a match may still be open: one that has begun and may be
// completed, become longer or turn out to be none with the next piece.
type Filter struct {
	g *Guard
	// buf is the end of the text passed on, which matches may depend on,
	// and from done the text held back.
	buf  string
	done int
}

// Filter returns a filter for one text.
func (g *Guard) Filter() *Filter { return &Filter{g: g} }

// Push adds a piece and returns the text to pass on, with the masked
// matches replaced; last says that no more follows. After ErrBlocked
// nothing held back may be passed on.
func (f *Filter) Push(piece string, last bool) (string, error) {
	f.buf += piece
	if len(f.buf) == f.done {
		return "", nil
	}
	upTo := len(f.buf)
	if !last {
		for _, r := range f.g.rules {
			upTo = min(upTo, r.open(f.buf))
		}
		upTo = max(upTo, f.done)
		if len(f.buf)-upTo > maxHeld {
			upTo = len(f.buf)
		}
		if upTo == f.done {
			return "", nil
		}
	}
	hits := f.g.scan(f.buf)
	// What begins in the text passed on was decided then: it was no match.
	hits = slices.DeleteFunc(hits, func(h hit) bool { return h.Start < f.done })
	// Never cut a match: hold it back whole, with what overlaps it.
	for cut := true; cut; {
		cut = false
		for _, h := range hits {
			if h.Start < upTo && h.End > upTo {
				upTo, cut = h.Start, true
			}
		}
	}
	if upTo == f.done && !last {
		return "", nil
	}
	n := 0
	for n < len(hits) && hits[n].Start < upTo {
		n++
	}
	out, err := f.g.apply(f.buf[:upTo], f.done, hits[:n])
	if err != nil {
		return "", err
	}
	context := upTo
	for _, r := range f.g.rules {
		context = min(context, lastRunes(f.buf[:upTo], r.context))
	}
	context = max(safety.RunStart(f.buf, context), upTo-maxHeld)
	for context < upTo && !utf8.RuneStart(f.buf[context]) {
		context++
	}
	f.buf, f.done = f.buf[context:], upTo-context
	return out, nil
}

// keepsReasoning reports a request, whose earlier reasoning carries the
// provider's signature.
func (g *Guard) keepsReasoning() bool { return g != nil && g.stage == safety.StageRequest }
