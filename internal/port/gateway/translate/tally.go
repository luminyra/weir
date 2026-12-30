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
	// provider sent, those of further choices and custom tools included.
	Received int
	// Thinking says that the provider reasoned, and ThinkingShown that it
	// sent text of that, a summary or the whole.
	Thinking, ThinkingShown bool
	// Ended reports that the provider ended the answer. Until then what it
	// reported may be of the beginning alone.
	Ended bool
	// Spoke is when the first word or call of a stream came.
	Spoke time.Time

	// thought is the part of Received that is reasoning; began is when the
	// stream's first event came, since when it has been reasoning, and
	// reasoned how long it did before.
	thought      int
	began, since time.Time
	reasoned     time.Duration
}

// begin notes the first event of a stream, which is not a word yet.
func (t *Tally) begin(now time.Time) {
	if t.began.IsZero() {
		t.began = now
	}
}

// reason notes that the provider reasons from now on.
func (t *Tally) reason(now time.Time) {
	if t.since.IsZero() {
		t.since = now
	}
}

// rest notes that the provider stopped reasoning, at the latest.
func (t *Tally) rest(now time.Time) {
	if !t.since.IsZero() {
		t.reasoned += now.Sub(t.since)
		t.since = time.Time{}
	}
}

// speak notes a word, or the start of a call.
func (t *Tally) speak(now time.Time) {
	t.rest(now)
	if t.Spoke.IsZero() {
		t.Spoke = now
	}
}

// Reasoned is how long a stream that broke off at end was seen to reason:
// between the events that say so or, where the provider's API has none,
// from its first event to its first word. The time before the first event
// is the provider's queue as far as weir can tell, and pauses between words
// are those of writing.
func (t Tally) Reasoned(end time.Time, tells bool) time.Duration {
	if !t.Thinking && !tells && !t.began.IsZero() {
		if !t.Spoke.IsZero() {
			end = t.Spoke
		}
		return end.Sub(t.began)
	}
	t.rest(end)
	return t.reasoned
}

// Written estimates the tokens of the text and tool arguments received.
func (t Tally) Written() int64 { return int64(t.Received-t.thought+3) / 4 }

// TallyOf is the tally of a whole answer.
func TallyOf(r *Answer) Tally {
	t := Tally{Usage: r.Usage, Ended: true, Received: r.Unseen}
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
	return &tallyDecoder{StreamDecoder: d.Dialect.NewStreamDecoder(), t: d.t}
}

type tallyDecoder struct {
	loom.StreamDecoder
	t *Tally
	// unseen is how much of the output without events t counts.
	unseen int
}

func (d *tallyDecoder) count(emit func(loom.Event) error) func(loom.Event) error {
	return func(e loom.Event) error {
		now := time.Now()
		d.t.begin(now)
		switch e.Kind {
		case loom.EventPartStart:
			d.t.think(e.Part, "")
			if e.Part == loom.PartThinking || e.Part == loom.PartRedactedThinking {
				d.t.reason(now)
			} else {
				d.t.speak(now)
			}
		case loom.EventPartStop:
			d.t.rest(now)
		case loom.EventThinking:
			d.t.think(loom.PartThinking, e.Text)
			d.t.reason(now)
			d.t.thought += len(e.Text)
			d.t.Received += len(e.Text)
		case loom.EventText, loom.EventArgs:
			d.t.speak(now)
			d.t.Received += len(e.Text)
		case loom.EventStop:
			d.t.rest(now)
			d.t.Ended = true
		}
		return emit(e)
	}
}

func (d *tallyDecoder) Decode(e sse.Event, emit func(loom.Event) error) error {
	err := d.StreamDecoder.Decode(e, d.count(emit))
	if u, ok := d.StreamDecoder.(loom.UnseenCounter); ok && u.Unseen() > d.unseen {
		now := time.Now()
		d.t.begin(now)
		d.t.speak(now)
		d.t.Received += u.Unseen() - d.unseen
		d.unseen = u.Unseen()
	}
	return err
}

func (d *tallyDecoder) Close(emit func(loom.Event) error) error {
	return d.StreamDecoder.Close(d.count(emit))
}
