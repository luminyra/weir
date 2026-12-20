package websearch

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"

	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/domain/rewrite"
)

// RawHeader asks for the vendor's own search payloads, like the
// extension's raw.
const RawHeader = "X-Weir-Web-Search-Raw"

// maxRaw caps the raw payload weir keeps of one request.
const maxRaw = 8 << 20

// Report is the weir_web_search member of an answer: what was searched
// and cited, in one shape for every API and vendor.
type Report struct {
	// SentModel records the resolved target separately from vendor version labels.
	SentModel string `json:"sent_model,omitempty"`

	// Adapter is the vendor mechanism that searched, empty for a request
	// weir translated without an adapter.
	Adapter string `json:"adapter,omitempty"`
	// Model is the model that answered, as the vendor names it in its
	// answer, such as a dated snapshot; the model weir sent when the
	// answer names none, as DashScope's native API does not.
	Model string `json:"model,omitempty"`
	// Searches counts the searches, as they are billed.
	Searches int64 `json:"searches"`
	// Queries are the queries searched, where the vendor says.
	Queries []string `json:"queries,omitempty"`
	// Sources are the results, each URL once.
	Sources []ReportSource `json:"sources"`
	// Citations bind spans of the answer's text, all its text parts
	// joined, to sources.
	Citations []ReportCitation `json:"citations"`
	// Raw holds the vendor's own answers, when asked for.
	Raw *Raw `json:"raw,omitempty"`
}

// ReportSource is one search result.
type ReportSource struct {
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	Snippet string `json:"snippet,omitempty"`
	PageAge string `json:"page_age,omitempty"`
}

// ReportCitation binds a span of the answer to a source. Start and End
// count Unicode code points; both are absent for a citation the vendor
// bound to no span.
type ReportCitation struct {
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	Snippet string `json:"snippet,omitempty"`
	Start   *int   `json:"start,omitempty"`
	End     *int   `json:"end,omitempty"`
	// Text is the cited span of the answer.
	Text string `json:"text,omitempty"`
}

// Raw is what the vendor answered: each answer of the model, the events'
// data of a stream, and the answers of a search API weir called.
type Raw struct {
	Responses []jsontext.Value `json:"responses"`
	Searches  []jsontext.Value `json:"searches,omitempty"`
	// Truncated reports a payload over 8 MiB, of which the rest is left
	// out.
	Truncated bool `json:"truncated,omitempty"`
}

// NewReport summarizes an answer's searches and citations. sent is the
// model weir asked the vendor for.
func NewReport(adapter, sent string, r *loom.Response) *Report {
	model := strings.TrimSpace(r.Model)
	if model == "" {
		model = sent
	}
	rep := &Report{Adapter: adapter, Model: model, Searches: r.Usage.WebSearches, Sources: []ReportSource{}, Citations: []ReportCitation{}}
	for _, s := range Sources(r) {
		rep.Sources = append(rep.Sources, ReportSource(s))
	}
	base := 0
	for _, p := range r.Parts {
		switch p.Kind {
		case loom.PartWebSearch:
			if p.Search != nil && p.Search.Query != "" {
				rep.Queries = append(rep.Queries, p.Search.Query)
			}
		case loom.PartText:
			runes := []rune(p.Text)
			for _, c := range p.Citations {
				rc := ReportCitation{URL: c.URL, Title: c.Title, Snippet: c.Snippet}
				if c.End > c.Start && c.Start >= 0 && c.End <= len(runes) {
					start, end := base+c.Start, base+c.End
					rc.Start, rc.End, rc.Text = &start, &end, string(runes[c.Start:c.End])
				}
				rep.Citations = append(rep.Citations, rc)
			}
			base += len(runes)
		}
	}
	return rep
}

// AddRaw keeps a vendor's answer in the report's raw payload: a JSON
// body as it is, an event stream as the data of its events, or a loop's
// record.
func (rep *Report) AddRaw(body []byte) {
	if rep.Raw == nil {
		rep.Raw = &Raw{Responses: []jsontext.Value{}}
	}
	for _, v := range jsonValues(body) {
		if rep.size()+len(v) > maxRaw {
			rep.Raw.Truncated = true
			return
		}
		rep.Raw.Responses = append(rep.Raw.Responses, v)
	}
}

// AddRecord keeps a loop's answers in the raw payload.
func (rep *Report) AddRecord(rec Record) {
	for _, v := range rec.ModelResponses {
		rep.AddRaw(v)
	}
	for _, v := range rec.SearchResponses {
		if rep.size()+len(v) > maxRaw {
			rep.Raw.Truncated = true
			return
		}
		rep.Raw.Searches = append(rep.Raw.Searches, v)
	}
}

func (rep *Report) size() int {
	n := 0
	for _, v := range rep.Raw.Responses {
		n += len(v)
	}
	for _, v := range rep.Raw.Searches {
		n += len(v)
	}
	return n
}

// jsonValues reads a JSON body as one value, or an event stream as the
// JSON data of its events.
func jsonValues(body []byte) []jsontext.Value {
	if t := bytes.TrimSpace(body); jsontext.Value(t).IsValid() {
		return []jsontext.Value{jsontext.Value(t).Clone()}
	}
	var out []jsontext.Value
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		data, ok := bytes.CutPrefix(bytes.TrimSpace(sc.Bytes()), []byte("data:"))
		if !ok {
			continue
		}
		if data = bytes.TrimSpace(data); jsontext.Value(data).IsValid() {
			out = append(out, jsontext.Value(data).Clone())
		}
	}
	return out
}

// Inject writes the report as the weir_web_search member of a JSON
// answer body, leaving the other members' bytes as they are.
func Inject(body []byte, rep *Report) []byte {
	obj, err := rewrite.Members(body)
	if err != nil || obj == nil {
		return body
	}
	b, err := json.Marshal(rep, json.Deterministic(true))
	if err != nil {
		return body
	}
	obj.Set(Member, b)
	return obj.Encode()
}

// Event is the server-sent event that carries the report at the end of a
// stream, before Chat Completions' [DONE].
func Event(rep *Report) []byte {
	b, _ := json.Marshal(rep, json.Deterministic(true))
	return append(append([]byte("event: "+Member+"\ndata: "), b...), "\n\n"...)
}

// Tee keeps a copy of a stream, up to 8 MiB, for the raw payload.
type Tee struct {
	R   io.Reader
	Buf bytes.Buffer
}

func (t *Tee) Read(p []byte) (int, error) {
	n, err := t.R.Read(p)
	if n > 0 && t.Buf.Len() < maxRaw {
		t.Buf.Write(p[:min(n, maxRaw-t.Buf.Len())])
	}
	return n, err
}

// HoldDone is a writer that holds back Chat Completions' closing
// "data: [DONE]" event, so that the report goes before it.
type HoldDone struct {
	W    io.Writer
	done bool
}

var doneEvent = []byte("data: [DONE]\n\n")

func (h *HoldDone) Write(p []byte) (int, error) {
	if i := bytes.Index(p, doneEvent); i >= 0 && (i == 0 || p[i-1] == '\n') {
		h.done = true
		rest := append(bytes.Clone(p[:i]), p[i+len(doneEvent):]...)
		if len(rest) > 0 {
			if _, err := h.W.Write(rest); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	}
	return h.W.Write(p)
}

// Flush flushes the underlying writer.
func (h *HoldDone) Flush() {
	if f, ok := h.W.(interface{ Flush() error }); ok {
		_ = f.Flush()
	} else if f, ok := h.W.(interface{ Flush() }); ok {
		f.Flush()
	}
}

// Close writes the report, when there is one, then the [DONE] held back.
func (h *HoldDone) Close(rep *Report) error {
	if rep != nil {
		if _, err := h.W.Write(Event(rep)); err != nil {
			return err
		}
	}
	if h.done {
		if _, err := h.W.Write(doneEvent); err != nil {
			return err
		}
	}
	h.Flush()
	return nil
}
