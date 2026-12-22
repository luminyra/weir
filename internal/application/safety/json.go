package safety

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"slices"
	"strings"
)

// opaque are the members of the model APIs that hold no text a person or
// a model wrote: identifiers and names, schemas, settings, signatures and
// encoded media. Outside the arguments and results of tools, their values
// are neither checked nor changed.
var opaque = map[string]bool{
	"id": true, "call_id": true, "tool_call_id": true, "tool_use_id": true, "item_id": true,
	"previous_response_id": true, "response_id": true, "responseId": true, "conversation": true,
	"model": true, "modelVersion": true, "role": true, "type": true, "object": true, "status": true, "name": true,
	"finish_reason": true, "finishReason": true, "stop_reason": true, "stop": true, "stop_sequence": true, "stop_sequences": true, "stopSequences": true,
	"signature": true, "thoughtSignature": true, "thought_signature": true, "encrypted_content": true, "encrypted_index": true,
	"data": true, "file_data": true, "b64_json": true, "media_type": true, "mimeType": true, "mime_type": true, "file_id": true, "container": true,
	"cache_control": true, "parameters": true, "parametersJsonSchema": true, "input_schema": true, "json_schema": true, "schema": true,
	"responseSchema": true, "response_schema": true, "responseJsonSchema": true, "tool_choice": true, "toolConfig": true, "tool_config": true,
	"metadata": true, "user": true, "safety_identifier": true, "prompt_cache_key": true, "service_tier": true, "system_fingerprint": true,
	"encoding_format": true, "voice": true, "include": true,
}

// probabilities repeat the answer's text token by token, which no scan of
// a token alone would catch; they go when a text of the body was masked.
var probabilities = map[string]bool{"logprobs": true, "logprobsResult": true, "top_logprobs": true}

type edit struct {
	start, end int
	with       []byte
}

type walker struct {
	g    *Guard
	body []byte
	dec  *jsontext.Decoder
	// texts, when set, collects the texts instead of checking them.
	texts *[]string
	edits []edit
	probs []edit
}

// JSON checks the texts of a request or response body of any of the model
// APIs, and the arguments and results of tools in it, and returns it with
// the masked matches replaced, or ErrBlocked. Every other byte stays. A
// body that is no JSON is an error.
func (g *Guard) JSON(body []byte) ([]byte, error) {
	if g == nil {
		return body, nil
	}
	w := walker{g: g}
	if err := w.walk(body, false); err != nil {
		return nil, err
	}
	if len(w.edits) == 0 {
		return body, nil
	}
	return splice(body, append(w.edits, w.probs...)), nil
}

// Texts returns the texts JSON checks in a body.
func Texts(body []byte) ([]string, error) {
	var out []string
	w := walker{texts: &out}
	if err := w.walk(body, false); err != nil {
		return nil, err
	}
	return out, nil
}

func splice(body []byte, edits []edit) []byte {
	slices.SortFunc(edits, func(a, b edit) int { return a.start - b.start })
	out := make([]byte, 0, len(body))
	at := 0
	for _, e := range edits {
		if e.start < at {
			continue // inside probabilities already dropped
		}
		out = append(append(out, body[at:e.start]...), e.with...)
		at = e.end
	}
	return append(out, body[at:]...)
}

func (w *walker) walk(body []byte, data bool) error {
	w.body = body
	w.dec = jsontext.NewDecoder(bytes.NewReader(body), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	if err := w.value("", data); err != nil {
		return err
	}
	if _, err := w.dec.ReadToken(); err != io.EOF {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	return nil
}

// value reads the next value, the member key of its object. data says that
// it belongs to a tool's arguments or result, where every member counts.
func (w *walker) value(key string, data bool) error {
	switch kind := w.dec.PeekKind(); kind {
	case '{', '[':
		if !data {
			switch key {
			case "arguments", "args", "response":
				data = true
			case "input":
				data = kind == '{'
			}
		}
		if _, err := w.dec.ReadToken(); err != nil {
			return err
		}
		// The data of a source of type text, a plain text document in
		// Anthropic's API, is text. The type may come after it.
		var documents []edit
		plain := false
		for w.dec.PeekKind() != kind+2 { // ']' and '}' follow their openers
			member := ""
			if kind == '{' {
				name, err := w.dec.ReadToken()
				if err != nil {
					return err
				}
				member = name.String()
				if !data && (member == "data" || member == "type") && w.dec.PeekKind() == '"' {
					v, err := w.dec.ReadValue()
					if err != nil {
						return err
					}
					if end := int(w.dec.InputOffset()); member == "data" {
						documents = append(documents, edit{start: end - len(v), end: end})
					} else {
						kind, _ := jsontext.AppendUnquote(nil, v)
						plain = plain || string(kind) == "text"
					}
					continue
				}
				if !data && opaque[member] {
					if err := w.dec.SkipValue(); err != nil {
						return err
					}
					continue
				}
				if !data && probabilities[member] {
					v, err := w.dec.ReadValue()
					if err != nil {
						return err
					}
					end := int(w.dec.InputOffset())
					empty := []byte("null")
					if v.Kind() == '[' {
						empty = []byte("[]")
					}
					w.probs = append(w.probs, edit{end - len(v), end, empty})
					continue
				}
			}
			if err := w.value(member, data); err != nil {
				return err
			}
		}
		if _, err := w.dec.ReadToken(); err != nil || !plain {
			return err
		}
		for _, d := range documents {
			if err := w.text("data", w.body[d.start:d.end], d.end, false); err != nil {
				return err
			}
		}
		return nil
	case '"':
		v, err := w.dec.ReadValue()
		if err != nil {
			return err
		}
		end := int(w.dec.InputOffset())
		return w.text(key, v, end, data)
	case '0':
		v, err := w.dec.ReadValue()
		if err != nil || !data {
			return err
		}
		// A number such as a card number is text to a policy; masked, it
		// is a string.
		end, n := int(w.dec.InputOffset()), string(v)
		if len(n) < 8 {
			return nil
		}
		out, err := w.check(n)
		if err == nil && out != n {
			w.edits = append(w.edits, edit{end - len(n), end, quote(out)})
		}
		return err
	default:
		return w.dec.SkipValue()
	}
}

func (w *walker) check(s string) (string, error) {
	if w.texts != nil {
		*w.texts = append(*w.texts, s)
		return s, nil
	}
	return w.g.Text(s)
}

func (w *walker) text(key string, v jsontext.Value, end int, data bool) error {
	size := len(v)
	raw, _ := jsontext.AppendUnquote(nil, v) // text that is not UTF-8 is read with replacements
	s := string(raw)
	if s == "" || (strings.HasPrefix(s, "data:") && strings.Contains(s[:min(len(s), 256)], ";base64,")) {
		return nil
	}
	out := s
	var err error
	if inner := strings.TrimSpace(s); key == "arguments" && !data && inner != "" && (inner[0] == '{' || inner[0] == '[') && jsontext.Value(inner).IsValid() {
		// Arguments of a function call, as JSON in a string.
		nested := walker{g: w.g, texts: w.texts}
		if err = nested.walk([]byte(s), true); err == nil && len(nested.edits) > 0 {
			out = string(splice([]byte(s), nested.edits))
		}
	} else {
		out, err = w.check(s)
	}
	if err != nil || out == s {
		return err
	}
	if key == "thinking" && w.g.keepsReasoning() {
		return nil // signed: the provider takes it back unchanged only
	}
	w.edits = append(w.edits, edit{end - size, end, quote(out)})
	return nil
}

func quote(s string) []byte {
	b, _ := jsontext.AppendQuote(nil, s)
	return b
}

// Arguments checks the arguments of a tool call, a JSON value in s. What
// is no JSON is checked as text.
func (g *Guard) Arguments(s string) (string, error) {
	if g == nil || s == "" {
		return s, nil
	}
	if !jsontext.Value(s).IsValid() {
		return g.Text(s)
	}
	w := walker{g: g}
	if err := w.walk([]byte(s), true); err != nil {
		return "", err
	}
	return string(splice([]byte(s), w.edits)), nil
}
