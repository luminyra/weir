// Package rewrite holds the rules that change the requests weir sends to
// providers: members of the body to set, default, remove or cap, headers
// to set or remove, and whether weir marks prompt cache breakpoints. A
// route and a provider each hold a list of rules; a rule applies to the
// upstream body, in the API the provider speaks, of the targets it
// matches.
package rewrite

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/luminyra/weir/internal/domain"
)

// MaxRules caps the rules of one route or provider.
const MaxRules = 32

// maxDepth caps the members of a path.
const maxDepth = 8

// Rule is one rewrite: what it applies to, and what it changes. Within a
// rule, Remove applies first, then Default, Set and Cap.
type Rule struct {
	// Models are the upstream models the rule applies to, as names or
	// patterns with *; empty applies to every model.
	Models []string `json:"models,omitempty"`
	// Dialects are the upstream APIs the rule applies to: openai,
	// responses, anthropic, gemini, rerank or decisions; empty applies to
	// every API.
	Dialects []string `json:"dialects,omitempty"`
	// Set writes members, replacing what the body holds; a path is
	// members joined with dots, such as "thinking.budget_tokens", and
	// missing objects on the way are created.
	Set map[string]jsontext.Value `json:"set,omitempty"`
	// Default writes members the body does not hold.
	Default map[string]jsontext.Value `json:"default,omitempty"`
	// Remove deletes members.
	Remove []string `json:"remove,omitempty"`
	// Cap lowers numbers above a limit to it, such as max_tokens; a
	// member the body does not hold stays absent.
	Cap map[string]float64 `json:"cap,omitempty"`
	// Headers set upstream request headers; an empty value removes one.
	Headers map[string]string `json:"headers,omitempty"`
	// AutoCache, when set, turns weir's automatic prompt cache
	// breakpoints on or off for the requests the rule matches.
	AutoCache *bool `json:"auto_cache,omitempty"`
}

// Dialects a rule may name.
var dialects = []string{"openai", "responses", "anthropic", "gemini", "rerank", "decisions"}

// reserved are the top-level members weir itself owns: the model it
// routes to, whether the answer streams, and the stream options that
// carry its usage.
var reserved = []string{"model", "stream", "stream_options"}

// forbiddenHeaders carry credentials, which belong in a provider's
// credentials, or frame the request, which weir sets.
var forbiddenHeaders = []string{
	"authorization", "x-api-key", "x-goog-api-key", "api-key", "proxy-authorization",
	"host", "content-length", "content-type", "content-encoding", "transfer-encoding", "connection", "accept",
}

// Validate checks a list of rules.
func Validate(rules []Rule) error {
	if len(rules) > MaxRules {
		return domain.Invalid("rewrite", fmt.Sprintf("must have at most %d rules", MaxRules))
	}
	for i := range rules {
		if err := rules[i].validate(fmt.Sprintf("rewrite[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Rule) validate(field string) error {
	for _, m := range r.Models {
		if _, err := path.Match(m, ""); err != nil || m == "" {
			return domain.Invalid(field+".models", fmt.Sprintf("%q is not a valid pattern", m))
		}
	}
	for _, d := range r.Dialects {
		if !slices.Contains(dialects, d) {
			return domain.Invalid(field+".dialects", fmt.Sprintf("unknown API %q; APIs are %s", d, strings.Join(dialects, ", ")))
		}
	}
	for p, v := range r.Set {
		if err := checkPath(field+".set", p); err != nil {
			return err
		}
		if !v.IsValid() {
			return domain.Invalid(field+".set."+p, "must be a JSON value")
		}
	}
	for p, v := range r.Default {
		if err := checkPath(field+".default", p); err != nil {
			return err
		}
		if !v.IsValid() {
			return domain.Invalid(field+".default."+p, "must be a JSON value")
		}
	}
	for _, p := range r.Remove {
		if err := checkPath(field+".remove", p); err != nil {
			return err
		}
	}
	for p := range r.Cap {
		if err := checkPath(field+".cap", p); err != nil {
			return err
		}
	}
	for h := range r.Headers {
		if h == "" || strings.ContainsAny(h, " \t\r\n:") {
			return domain.Invalid(field+".headers", fmt.Sprintf("%q is not a header name", h))
		}
		if slices.Contains(forbiddenHeaders, strings.ToLower(h)) {
			return domain.Invalid(field+".headers", "weir sets "+h+"; put secrets in a provider's credentials")
		}
	}
	for _, v := range r.Headers {
		if strings.ContainsAny(v, "\r\n\x00") {
			return domain.Invalid(field+".headers", "a value must not contain line breaks")
		}
	}
	if len(r.Set)+len(r.Default)+len(r.Remove)+len(r.Cap)+len(r.Headers) == 0 && r.AutoCache == nil {
		return domain.Invalid(field, "changes nothing")
	}
	return nil
}

// checkPath checks a member path: names joined with dots, none empty,
// not one of the members weir owns.
func checkPath(field, p string) error {
	parts := strings.Split(p, ".")
	switch {
	case p == "" || slices.Contains(parts, ""):
		return domain.Invalid(field, fmt.Sprintf("%q is not a path of member names joined with dots", p))
	case len(parts) > maxDepth:
		return domain.Invalid(field, fmt.Sprintf("%q is deeper than %d members", p, maxDepth))
	case slices.Contains(reserved, parts[0]):
		return domain.Invalid(field, fmt.Sprintf("weir sets %q itself", parts[0]))
	}
	return nil
}

// Matches reports whether the rule applies to a target: its upstream API
// and model.
func (r *Rule) Matches(dialect, model string) bool {
	if len(r.Dialects) > 0 && !slices.Contains(r.Dialects, dialect) {
		return false
	}
	if len(r.Models) == 0 {
		return true
	}
	model = strings.ToLower(model)
	for _, p := range r.Models {
		if ok, _ := path.Match(strings.ToLower(p), model); ok {
			return true
		}
	}
	return false
}

// Plan is what the rules matching one target change, in order.
type Plan struct {
	rules []*Rule
	// AutoCache says whether weir marks prompt cache breakpoints.
	AutoCache bool
}

// For returns the plan of a target: the rules of each list that match its
// upstream API and model, in the order given, starting from autoCache.
func For(autoCache bool, dialect, model string, lists ...[]Rule) Plan {
	p := Plan{AutoCache: autoCache}
	for _, list := range lists {
		for i := range list {
			r := &list[i]
			if !r.Matches(dialect, model) {
				continue
			}
			p.rules = append(p.rules, r)
			if r.AutoCache != nil {
				p.AutoCache = *r.AutoCache
			}
		}
	}
	return p
}

// Empty reports whether the plan changes neither body nor headers.
func (p Plan) Empty() bool { return len(p.rules) == 0 }

// Rules counts the rules that apply.
func (p Plan) Rules() int { return len(p.rules) }

// Headers returns the headers the rules set, in order, the last rule's
// value winning; an empty value removes the header.
func (p Plan) Headers() []Header {
	var out []Header
	for _, r := range p.rules {
		for _, k := range sortedKeys(r.Headers) {
			out = append(out, Header{Name: k, Value: r.Headers[k]})
		}
	}
	return out
}

// Sets reports whether a rule writes a top-level member whole, so that its
// value is the admin's, whatever the client sent.
func (p Plan) Sets(member string) bool {
	return slices.ContainsFunc(p.rules, func(r *Rule) bool { _, ok := r.Set[member]; return ok })
}

// Removes reports whether a rule takes out the member at a path, or one that
// holds it.
func (p Plan) Removes(path string) bool {
	return slices.ContainsFunc(p.rules, func(r *Rule) bool {
		return slices.ContainsFunc(r.Remove, func(m string) bool { return m == path || strings.HasPrefix(path, m+".") })
	})
}

// Cap returns the least that the rules cap a member at whose path is one that
// names reports.
func (p Plan) Cap(names func(path string) bool) (least float64, ok bool) {
	for _, r := range p.rules {
		for path, limit := range r.Cap {
			if names(path) && (!ok || limit < least) {
				least, ok = limit, true
			}
		}
	}
	return least, ok
}

// Header is a header to set, or with an empty value to remove.
type Header struct{ Name, Value string }

// Body applies the rules to a JSON object body. A body the rules do not
// change is returned as it is; members untouched keep their bytes and
// their order.
func (p Plan) Body(body []byte) ([]byte, error) {
	out := body
	for _, r := range p.rules {
		var err error
		for _, k := range r.Remove {
			if out, err = Edit(out, k, false, func(jsontext.Value, bool) (jsontext.Value, Op) { return nil, Delete }); err != nil {
				return nil, err
			}
		}
		for _, k := range sortedKeys(r.Default) {
			v := r.Default[k]
			if out, err = Edit(out, k, true, func(_ jsontext.Value, ok bool) (jsontext.Value, Op) {
				if ok {
					return nil, Keep
				}
				return v, Write
			}); err != nil {
				return nil, err
			}
		}
		for _, k := range sortedKeys(r.Set) {
			v := r.Set[k]
			if out, err = Edit(out, k, true, func(jsontext.Value, bool) (jsontext.Value, Op) { return v, Write }); err != nil {
				return nil, err
			}
		}
		for _, k := range sortedKeys(r.Cap) {
			limit := r.Cap[k]
			if out, err = Edit(out, k, false, func(old jsontext.Value, ok bool) (jsontext.Value, Op) {
				if !ok || old.Kind() != '0' {
					return nil, Keep
				}
				n, err := strconv.ParseFloat(string(old), 64)
				if err != nil || n <= limit {
					return nil, Keep
				}
				return jsontext.Value(strconv.FormatFloat(limit, 'f', -1, 64)), Write
			}); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Op is what an edit does to a member.
type Op uint8

// The edits.
const (
	// Keep leaves the member as it is.
	Keep Op = iota
	// Write sets the member to the value returned.
	Write
	// Delete removes the member.
	Delete
)

// Edit changes the member at a dotted path of a JSON object: f receives
// its value, if the object holds it, and says what to do. With create,
// objects missing on the way are made for a Write; a member on the way
// that is not an object leaves the body as it is. Members untouched keep
// their bytes and order.
func Edit(obj []byte, dotted string, create bool, f func(old jsontext.Value, ok bool) (jsontext.Value, Op)) ([]byte, error) {
	out, _, err := edit(obj, strings.Split(dotted, "."), create, f)
	return out, err
}

func edit(obj []byte, path []string, create bool, f func(jsontext.Value, bool) (jsontext.Value, Op)) ([]byte, bool, error) {
	ms, err := Members(obj)
	if err != nil {
		return nil, false, err
	}
	if ms == nil {
		return obj, false, nil
	}
	i := ms.index(path[0])
	if len(path) == 1 {
		var old jsontext.Value
		if i >= 0 {
			old = ms[i].Value
		}
		v, op := f(old, i >= 0)
		switch {
		case op == Write && i >= 0:
			ms[i].Value = v
		case op == Write:
			ms = append(ms, Member{Name: path[0], Value: v})
		case op == Delete && i >= 0:
			ms = slices.Delete(ms, i, i+1)
		default:
			return obj, false, nil
		}
		return ms.Encode(), true, nil
	}
	var child []byte
	switch {
	case i >= 0 && ms[i].Value.Kind() == '{':
		child = ms[i].Value
	case i < 0 && create:
		child = []byte("{}")
	default:
		return obj, false, nil
	}
	child, changed, err := edit(child, path[1:], create, f)
	if err != nil || !changed {
		return obj, false, err
	}
	if i >= 0 {
		ms[i].Value = child
	} else {
		ms = append(ms, Member{Name: path[0], Value: child})
	}
	return ms.Encode(), true, nil
}

// Member is a member of a JSON object.
type Member struct {
	Name  string
	Value jsontext.Value
}

// Object is a JSON object's members in order.
type Object []Member

// Members reads the members of a JSON object in order; it returns nil for
// another JSON value.
func Members(data []byte) (Object, error) {
	data = bytes.TrimLeft(data, " \t\r\n")
	if jsontext.Value(data).Kind() != '{' {
		if !jsontext.Value(data).IsValid() {
			return nil, fmt.Errorf("rewrite: the body is not valid JSON")
		}
		return nil, nil
	}
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	ms := Object{}
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		// A token is valid only until the next read.
		name := tok.String()
		v, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		ms = append(ms, Member{Name: name, Value: v.Clone()})
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return nil, fmt.Errorf("rewrite: data after the JSON object")
	}
	return ms, nil
}

// Each calls f with the members of a JSON object in order, without copying
// them: a value is valid only during its call. It does nothing for another
// JSON value.
func Each(data []byte, f func(name string, v jsontext.Value)) error {
	dec := jsontext.NewDecoder(bytes.NewBuffer(data)) // which it reads in place
	if dec.PeekKind() != '{' {
		return dec.SkipValue()
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		name := tok.String()
		v, err := dec.ReadValue()
		if err != nil {
			return err
		}
		f(name, v)
	}
	_, err := dec.ReadToken()
	return err
}

func (o Object) index(name string) int {
	for i, m := range o {
		if m.Name == name {
			return i
		}
	}
	return -1
}

// Get returns the value of a member.
func (o Object) Get(name string) (jsontext.Value, bool) {
	if i := o.index(name); i >= 0 {
		return o[i].Value, true
	}
	return nil, false
}

// Set writes a member, appending it when the object lacks it.
func (o *Object) Set(name string, v jsontext.Value) {
	if i := o.index(name); i >= 0 {
		(*o)[i].Value = v
		return
	}
	*o = append(*o, Member{Name: name, Value: v})
}

// Encode writes the object.
func (o Object) Encode() []byte {
	n := 2
	for _, m := range o {
		n += len(m.Name) + len(m.Value) + 4
	}
	out := make([]byte, 0, n)
	out = append(out, '{')
	for i, m := range o {
		if i > 0 {
			out = append(out, ',')
		}
		out, _ = jsontext.AppendQuote(out, m.Name)
		out = append(out, ':')
		out = append(out, m.Value...)
	}
	return append(out, '}')
}
