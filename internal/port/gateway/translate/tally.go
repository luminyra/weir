package translate

import (
	"time"

	"github.com/luminyra/loom"
	"github.com/luminyra/trans/sse"
)

// Tally is what an answer used: the tokens its provider reported, and what
// it takes to estimate them when the provider did not, or not in full.
type Tally struct {
	Usage
	// Received counts the bytes of text, reasoning and tool arguments the
	// provider sent.
	Received int
	// Thinking says that the provider reasoned, and ThinkingShown that it
	// sent text of that, a summary or the whole.
	Thinking, ThinkingShown bool
	// Ended reports that the provider ended the answer. Until then what it
	// reported may be of the beginning alone.
	Ended bool
	// Silence is when nothing but reasoning came.
	Silence Silence
}

// Silence measures the time in which a stream brings no text and no tool
// arguments, in stretches of a second or more: shorter ones are the pace of
// writing.
type Silence struct {
	first, last time.Time
	within      time.Duration
}

func stretch(from, to time.Time) time.Duration {
	if d := to.Sub(from); d >= time.Second {
		return d
	}
	return 0
}

func (s *Silence) heard(now time.Time) {
	if s.first.IsZero() {
		s.first = now
	} else {
		s.within += stretch(s.last, now)
	}
	s.last = now
}

// Between returns how long it was silent from the start of a request to its
// end.
func (s Silence) Between(start, end time.Time) time.Duration {
	if s.first.IsZero() {
		return stretch(start, end)
	}
	return stretch(start, s.first) + s.within + stretch(s.last, end)
}

// TallyOf is the tally of a whole answer.
func TallyOf(r *Answer) Tally {
	t := Tally{Usage: r.Usage, Ended: true}
	for _, p := range r.Parts {
		t.Received += len(p.Text)
		t.think(p.Kind, p.Text)
		if p.ToolCall != nil {
			t.Received += len(p.ToolCall.Args)
		}
	}
	return t
}

func (t *Tally) think(part loom.PartKind, text string) {
	if part == loom.PartThinking || part == loom.PartRedactedThinking {
		t.Thinking, t.ThinkingShown = true, t.ThinkingShown || part == loom.PartThinking && text != ""
	}
}

// Settle returns the tokens to charge, and whether they are estimated: the
// provider's when it reported them for the whole answer, else four bytes a
// token of what it sent, for the input tokens given.
func (t Tally) Settle(input int) (u Usage, estimated bool) {
	u = t.Usage
	if t.Ended && u.TotalInput() > 0 && (u.Output > 0 || t.Received == 0) {
		return u, false
	}
	if u.TotalInput() == 0 {
		u.Input = int64(input)
	}
	u.Output = max(u.Output, int64(t.Received+3)/4)
	return u, true
}

// tallied is a provider's dialect that counts what its streams carry. It
// has the dialect's name, so that loom still passes events through.
type tallied struct {
	loom.Dialect
	t *Tally
}

func (d tallied) NewStreamDecoder() loom.StreamDecoder {
	return tallyDecoder{d.Dialect.NewStreamDecoder(), d.t}
}

type tallyDecoder struct {
	loom.StreamDecoder
	t *Tally
}

func (d tallyDecoder) count(emit func(loom.Event) error) func(loom.Event) error {
	return func(e loom.Event) error {
		switch e.Kind {
		case loom.EventPartStart:
			d.t.think(e.Part, "")
		case loom.EventThinking:
			d.t.think(loom.PartThinking, e.Text)
		}
		switch e.Kind {
		case loom.EventText, loom.EventArgs:
			d.t.Silence.heard(time.Now())
			d.t.Received += len(e.Text)
		case loom.EventThinking:
			d.t.Received += len(e.Text)
		case loom.EventStop:
			d.t.Ended = true
		}
		return emit(e)
	}
}

func (d tallyDecoder) Decode(e sse.Event, emit func(loom.Event) error) error {
	return d.StreamDecoder.Decode(e, d.count(emit))
}

func (d tallyDecoder) Close(emit func(loom.Event) error) error {
	return d.StreamDecoder.Close(d.count(emit))
}
