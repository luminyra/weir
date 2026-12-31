// Package tools reads the tools that a request brings, so that every check of
// them sees the same ones. It reads a value once from start to end and copies
// none of it, however deep it nests.
package tools

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// Tool is what weir reads of a tool.
type Tool struct {
	Type string
	// Function is the name in its function member, and Environment the type in
	// its environment.
	Function, Environment string
	// Models are the models it names.
	Models []string
}

// Kind is the tool's type without the date of its version, as in
// web_search_20250305 and web_search_2025_08_26.
func (t *Tool) Kind() string {
	typ := t.Type
	for {
		i := strings.LastIndexByte(typ, '_')
		if i < 0 || i == len(typ)-1 || strings.Trim(typ[i+1:], "0123456789") != "" {
			return typ
		}
		typ = typ[:i]
	}
}

// Find returns the tools that a member of a request of a dialect brings and
// that pick picks: those of the member tools and, in the Responses API, also
// those in a namespace and those that the items of input load. The tools of an
// MCP server that an item lists are no tools of the request: the server's own
// entry stands for them. It is for every dialect but Gemini's, whose tools have
// no type.
func Find(dialect, member string, v jsontext.Value, pick func(*Tool) bool) []Tool {
	r := read(dialect, member, v, pick)
	return r.found
}

// Cut returns v without the tools that Find finds, nor a namespace or an item
// that brought no others, and whether there were any.
func Cut(dialect, member string, v jsontext.Value, pick func(*Tool) bool) (jsontext.Value, bool) {
	r := read(dialect, member, v, pick)
	if len(r.found) == 0 {
		return v, false
	}
	slices.SortFunc(r.cuts, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	out, at := make(jsontext.Value, 0, len(v)), int64(0)
	for _, c := range r.cuts {
		out = append(out, v[at:c.from]...)
		at = c.to
	}
	return append(out, v[at:]...), true
}

// Models reads the models a value names: a name, a list of names, or objects
// with a model.
func Models(v jsontext.Value) []string {
	r := reader{dec: decoder(v)}
	var out []string
	_ = r.models(&out)
	return out
}

func decoder(v jsontext.Value) *jsontext.Decoder { return jsontext.NewDecoder(bytes.NewBuffer(v)) }

func read(dialect, member string, v jsontext.Value, pick func(*Tool) bool) *reader {
	r := &reader{v: v, dec: decoder(v), pick: pick, responses: dialect == upstream.DialectResponses}
	if member == "tools" || member == "input" && r.responses {
		// What is no JSON ends the reading; no API takes it.
		_, _ = r.list(member == "input")
	}
	return r
}

// span is a part of the value to cut.
type span struct{ from, to int64 }

type reader struct {
	v         jsontext.Value
	dec       *jsontext.Decoder
	pick      func(*Tool) bool
	responses bool
	found     []Tool
	cuts      []span
}

// list reads a list of tools, or of items that may bring some, and reports
// whether nothing of it stays.
func (r *reader) list(items bool) (emptied bool, err error) {
	if r.dec.PeekKind() != '[' {
		return false, r.dec.SkipValue()
	}
	if _, err := r.dec.ReadToken(); err != nil {
		return false, err
	}
	kept, cut := false, false
	for r.dec.PeekKind() != ']' {
		from := r.dec.InputOffset()
		stays, err := r.element(items)
		if err != nil {
			return false, err
		}
		switch {
		case !stays:
			cut = true
			r.cuts = append(r.cuts, span{from, r.dec.InputOffset()})
		case !kept && cut:
			// It is the first now, and needs no comma before it.
			rest := r.v[from:]
			r.cuts = append(r.cuts, span{from, from + int64(len(rest)-len(bytes.TrimLeft(rest, ", \t\r\n")))})
		}
		kept = kept || stays
	}
	_, err = r.dec.ReadToken()
	return cut && !kept, err
}

// element reads a tool, or an item that may bring some, and reports whether it
// stays.
func (r *reader) element(item bool) (stays bool, err error) {
	if r.dec.PeekKind() != '{' {
		return true, r.dec.SkipValue()
	}
	var t Tool
	found, cuts, emptied := len(r.found), len(r.cuts), false
	err = r.object(func(name string) (err error) {
		switch {
		case name == "type":
			t.Type, err = r.text()
		case name == "model":
			err = r.models(&t.Models)
		case name == "function":
			t.Function, err = r.textOf("name")
		case name == "environment":
			t.Environment, err = r.textOf("type")
		case name == "tools" && r.responses:
			emptied, err = r.list(false)
		default:
			err = r.dec.SkipValue()
		}
		return err
	})
	if err != nil {
		return true, err
	}
	kind := t.Kind()
	switch {
	case item && kind != "mcp_list_tools", !item && r.responses && kind == "namespace":
		if emptied && (!item || kind == "additional_tools") {
			r.cuts = r.cuts[:cuts]
			return false, nil
		}
		return true, nil
	}
	// What other tools and items hold are no tools.
	r.found, r.cuts = r.found[:found], r.cuts[:cuts]
	if item || !r.pick(&t) {
		return true, nil
	}
	r.found = append(r.found, t)
	return false, nil
}

// object reads an object, f each member's value.
func (r *reader) object(f func(name string) error) error {
	if r.dec.PeekKind() != '{' {
		return r.dec.SkipValue()
	}
	if _, err := r.dec.ReadToken(); err != nil {
		return err
	}
	for r.dec.PeekKind() != '}' {
		name, err := r.dec.ReadToken()
		if err != nil {
			return err
		}
		if err := f(name.String()); err != nil {
			return err
		}
	}
	_, err := r.dec.ReadToken()
	return err
}

// text reads a string, and no other value.
func (r *reader) text() (string, error) {
	if r.dec.PeekKind() != '"' {
		return "", r.dec.SkipValue()
	}
	tok, err := r.dec.ReadToken()
	if err != nil {
		return "", err
	}
	return tok.String(), nil
}

// textOf reads a string that is a member of an object.
func (r *reader) textOf(member string) (s string, err error) {
	err = r.object(func(name string) (err error) {
		if name != member {
			return r.dec.SkipValue()
		}
		s, err = r.text()
		return err
	})
	return s, err
}

func (r *reader) models(out *[]string) error {
	switch r.dec.PeekKind() {
	case '"':
		m, err := r.text()
		*out = append(*out, m)
		return err
	case '{':
		return r.object(func(name string) error {
			if name != "model" {
				return r.dec.SkipValue()
			}
			return r.models(out)
		})
	case '[':
		if _, err := r.dec.ReadToken(); err != nil {
			return err
		}
		for r.dec.PeekKind() != ']' {
			if err := r.models(out); err != nil {
				return err
			}
		}
		_, err := r.dec.ReadToken()
		return err
	}
	return r.dec.SkipValue()
}
