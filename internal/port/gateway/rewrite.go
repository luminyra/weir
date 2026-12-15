package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// maxBreakpoints is how many cache breakpoints the Anthropic API takes
// in one request.
const maxBreakpoints = 4

var ephemeral = jsontext.Value(`{"type":"ephemeral"}`)

// rewritten is a target's request after its rewrite plan.
type rewritten struct {
	body    []byte
	headers []rewrite.Header
	// rules and breakpoints count what changed it, for the attempt span.
	rules, breakpoints int
}

// rewrite applies a candidate's plan to its upstream body: weir's cache
// breakpoints first, when the plan keeps them on, then the rules.
func (g *Gateway) rewrite(plan rewrite.Plan, c inference.Candidate, op upstream.Op, body []byte) (rewritten, error) {
	out := rewritten{body: body}
	if plan.AutoCache && op == upstream.OpGenerate && c.Endpoint.Dialect == upstream.DialectAnthropic {
		b, n, err := cacheBreakpoints(body)
		if err != nil {
			return out, err
		}
		out.body, out.breakpoints = b, n
	}
	if plan.Empty() {
		return out, nil
	}
	b, err := plan.Body(out.body)
	if err != nil {
		return out, err
	}
	out.body, out.headers, out.rules = b, plan.Headers(), plan.Rules()
	return out, nil
}

// setHeaders applies a rewrite's headers to an upstream request.
func setHeaders(h http.Header, hs []rewrite.Header) {
	for _, x := range hs {
		if x.Value == "" {
			h.Del(x.Name)
		} else {
			h.Set(x.Name, x.Value)
		}
	}
}

// cacheBreakpoints marks prompt cache breakpoints on an Anthropic
// Messages body that has none: on the last tool, at the end of the
// system prompt, on the last message and on the latest user message
// before it, which the previous turn of a conversation marked last. A
// single message is left alone: a one-off prompt gains nothing from a
// cache write. It returns the body and how many breakpoints it marked.
func cacheBreakpoints(body []byte) ([]byte, int, error) {
	if bytes.Contains(body, []byte(`"cache_control"`)) {
		return body, 0, nil
	}
	obj, err := rewrite.Members(body)
	if err != nil || obj == nil {
		return body, 0, err
	}
	n := 0
	if v, ok := obj.Get("tools"); ok {
		if items, err := elements(v); err == nil && len(items) > 0 {
			last, _ := rewrite.Members(items[len(items)-1])
			if last != nil {
				last.Set("cache_control", ephemeral)
				items[len(items)-1] = last.Encode()
				obj.Set("tools", encodeArray(items))
				n++
			}
		}
	}
	if v, ok := obj.Get("system"); ok {
		if marked, ok := markContent(v); ok {
			obj.Set("system", marked)
			n++
		}
	}
	if v, ok := obj.Get("messages"); ok {
		msgs, err := elements(v)
		if err == nil && len(msgs) > 1 {
			marks := []int{len(msgs) - 1}
			for i := len(msgs) - 2; i >= 0; i-- {
				if role(msgs[i]) == "user" {
					marks = append(marks, i)
					break
				}
			}
			changed := false
			for _, i := range marks {
				if n == maxBreakpoints {
					break
				}
				m, _ := rewrite.Members(msgs[i])
				if m == nil {
					continue
				}
				content, _ := m.Get("content")
				if marked, ok := markContent(content); ok {
					m.Set("content", marked)
					msgs[i] = m.Encode()
					changed = true
					n++
				}
			}
			if changed {
				obj.Set("messages", encodeArray(msgs))
			}
		}
	}
	if n == 0 {
		return body, 0, nil
	}
	return obj.Encode(), n, nil
}

// markContent marks the last block of a content or system value that
// can hold a breakpoint: not a thinking block, nor an empty text. A
// string becomes a text block.
func markContent(v jsontext.Value) (jsontext.Value, bool) {
	switch v.Kind() {
	case '"':
		var s string
		if json.Unmarshal(v, &s) != nil || s == "" {
			return nil, false
		}
		block := rewrite.Object{{Name: "type", Value: jsontext.Value(`"text"`)}, {Name: "text", Value: v}, {Name: "cache_control", Value: ephemeral}}
		return encodeArray([]jsontext.Value{block.Encode()}), true
	case '[':
		items, err := elements(v)
		if err != nil {
			return nil, false
		}
		for i := len(items) - 1; i >= 0; i-- {
			b, _ := rewrite.Members(items[i])
			if b == nil {
				continue
			}
			var t, text string
			if v, ok := b.Get("type"); ok {
				_ = json.Unmarshal(v, &t)
			}
			if t == "thinking" || t == "redacted_thinking" {
				continue
			}
			if v, ok := b.Get("text"); ok && t == "text" {
				if json.Unmarshal(v, &text) != nil || text == "" {
					continue
				}
			}
			b.Set("cache_control", ephemeral)
			items[i] = b.Encode()
			return encodeArray(items), true
		}
	}
	return nil, false
}

func role(msg jsontext.Value) string {
	var m struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(msg, &m)
	return m.Role
}

// elements reads the elements of a JSON array.
func elements(v jsontext.Value) ([]jsontext.Value, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '[' {
		return nil, errNotArray
	}
	var out []jsontext.Value
	for dec.PeekKind() != ']' {
		e, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		out = append(out, e.Clone())
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return nil, errNotArray
	}
	return out, nil
}

var errNotArray = errors.New("not a JSON array")

func encodeArray(items []jsontext.Value) jsontext.Value {
	out := []byte{'['}
	for i, e := range items {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, e...)
	}
	return append(out, ']')
}
