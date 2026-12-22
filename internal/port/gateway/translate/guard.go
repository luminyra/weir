package translate

import (
	"errors"
	"io"
	"slices"

	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/application/safety"
)

// StreamGuard applies content policies to an answer that streams. The
// zero Guard checks nothing.
type StreamGuard struct {
	Guard *safety.Guard
	// Refusal is the error the client gets when a policy blocks the
	// answer.
	Refusal loom.Error
	// Blocked reports that a policy ended the answer.
	Blocked bool
	// Received counts the bytes of text the provider sent, checked or
	// not, from which a blocked answer's tokens are estimated.
	Received int
}

// Dialect returns d with an encoder that checks what it writes. Text and
// reasoning pass on once no match can still be open in them; the
// arguments of a tool call once they are whole. A blocked answer ends
// with the refusal, and nothing held back is sent. The dialect never
// passes a provider's events through as they came, so the client gets
// only what loom reads of them.
func (s *StreamGuard) Dialect(d Dialect) Dialect {
	if s == nil || s.Guard == nil {
		return d
	}
	return guarded{d, s}
}

type guarded struct {
	loom.Dialect
	s *StreamGuard
}

// Name differs from the dialect's, so that loom encodes every event.
func (g guarded) Name() string { return "guarded " + g.Dialect.Name() }

func (g guarded) NewStreamEncoder(w io.Writer, opts *loom.Options) loom.StreamEncoder {
	return &guardedEncoder{enc: g.Dialect.NewStreamEncoder(w, opts), s: g.s, parts: map[int]*guardedPart{}}
}

type guardedPart struct {
	kind   loom.EventKind
	filter *safety.Filter
	args   []byte
	// signature comes after the text it signs, some of which may be held.
	signature *loom.Event
}

type guardedEncoder struct {
	enc   loom.StreamEncoder
	s     *StreamGuard
	parts map[int]*guardedPart
}

// maxArguments bounds the arguments of a tool call held to be checked.
const maxArguments = 16 << 20

func (e *guardedEncoder) Encode(ev loom.Event) error {
	if e.s.Blocked {
		return nil // the refusal ended the stream
	}
	return e.refuse(e.encode(ev))
}

// refuse ends the stream with the refusal when a policy blocked it.
func (e *guardedEncoder) refuse(err error) error {
	if !errors.Is(err, safety.ErrBlocked) {
		return err
	}
	e.s.Blocked = true
	refusal := e.s.Refusal
	if werr := e.enc.Encode(loom.Event{Kind: loom.EventError, Err: &refusal}); werr != nil {
		return werr
	}
	if werr := e.enc.Close(); werr != nil {
		return werr
	}
	return err
}

func (e *guardedEncoder) encode(ev loom.Event) error {
	g := e.s.Guard
	switch ev.Kind {
	case loom.EventPartStart:
		e.parts[ev.Index] = &guardedPart{}
		if ev.Search != nil {
			search, err := checkSearch(g, *ev.Search)
			if err != nil {
				return err
			}
			ev.Search = &search
		}
	case loom.EventText, loom.EventThinking:
		e.s.Received += len(ev.Text)
		p := e.part(ev.Index)
		if p.filter == nil {
			p.kind, p.filter = ev.Kind, g.Filter()
		}
		out, err := p.filter.Push(ev.Text, false)
		if err != nil || out == "" {
			return err
		}
		ev.Text = out
	case loom.EventArgs:
		e.s.Received += len(ev.Text)
		p := e.part(ev.Index)
		if len(p.args)+len(ev.Text) > maxArguments {
			return errors.New("the arguments of a tool call are too large to check")
		}
		p.args = append(p.args, ev.Text...)
		return nil
	case loom.EventSignature:
		if p := e.part(ev.Index); p.filter != nil {
			p.signature = &ev
			return nil
		}
	case loom.EventCitation:
		if ev.Citation != nil {
			c := *ev.Citation
			if err := checkTexts(g, &c.Title, &c.Snippet, &c.URL); err != nil {
				return err
			}
			ev.Citation = &c
		}
	case loom.EventPartStop:
		if err := e.finish(ev.Index); err != nil {
			return err
		}
	case loom.EventStop, loom.EventError:
		if err := e.finishAll(); err != nil {
			return err
		}
	}
	return e.enc.Encode(ev)
}

func (e *guardedEncoder) part(index int) *guardedPart {
	p := e.parts[index]
	if p == nil {
		p = &guardedPart{}
		e.parts[index] = p
	}
	return p
}

// finish sends what is held back of a part, now whole.
func (e *guardedEncoder) finish(index int) error {
	p := e.parts[index]
	if p == nil {
		return nil
	}
	delete(e.parts, index)
	if p.filter != nil {
		out, err := p.filter.Push("", true)
		if err != nil {
			return err
		}
		if out != "" {
			if err := e.enc.Encode(loom.Event{Kind: p.kind, Index: index, Text: out}); err != nil {
				return err
			}
		}
	}
	if p.signature != nil {
		if err := e.enc.Encode(*p.signature); err != nil {
			return err
		}
	}
	if len(p.args) > 0 {
		out, err := e.s.Guard.Arguments(string(p.args))
		if err != nil {
			return err
		}
		return e.enc.Encode(loom.Event{Kind: loom.EventArgs, Index: index, Text: out})
	}
	return nil
}

func (e *guardedEncoder) finishAll() error {
	open := make([]int, 0, len(e.parts))
	for i := range e.parts {
		open = append(open, i)
	}
	slices.Sort(open)
	for _, i := range open {
		if err := e.finish(i); err != nil {
			return err
		}
	}
	return nil
}

func (e *guardedEncoder) Close() error {
	if e.s.Blocked {
		return nil
	}
	if err := e.refuse(e.finishAll()); err != nil {
		return err
	}
	return e.enc.Close()
}

func checkSearch(g *safety.Guard, s loom.Search) (loom.Search, error) {
	s.Sources = slices.Clone(s.Sources)
	err := checkTexts(g, &s.Query)
	for i := range s.Sources {
		if err == nil {
			err = checkTexts(g, &s.Sources[i].Title, &s.Sources[i].Snippet, &s.Sources[i].URL)
		}
	}
	return s, err
}

func checkTexts(g *safety.Guard, texts ...*string) error {
	for _, t := range texts {
		out, err := g.Text(*t)
		if err != nil {
			return err
		}
		*t = out
	}
	return nil
}
