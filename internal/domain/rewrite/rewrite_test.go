package rewrite

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"testing"

	"github.com/luminyra/weir/internal/domain"
)

func TestPlanBody(t *testing.T) {
	rules := []Rule{{
		Remove:  []string{"parallel_tool_calls", "metadata.user_id"},
		Default: map[string]jsontext.Value{"temperature": jsontext.Value(`0.6`), "top_p": jsontext.Value(`0.9`)},
		Set:     map[string]jsontext.Value{"thinking.type": jsontext.Value(`"enabled"`), "thinking.budget_tokens": jsontext.Value(`2048`)},
		Cap:     map[string]float64{"max_tokens": 4096, "absent": 1},
	}}
	body := []byte(` {"model":"m","messages":[{"role":"user","content":"hi"}],"max_tokens":32000,"temperature":1,"parallel_tool_calls":true,"metadata":{"user_id":"u","x":1}}`)
	out, err := For(true, "anthropic", "m", rules).Body(body)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"m","messages":[{"role":"user","content":"hi"}],"max_tokens":4096,"temperature":1,"metadata":{"x":1},"top_p":0.9,"thinking":{"budget_tokens":2048,"type":"enabled"}}`
	if string(out) != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}

func TestPlanUnchanged(t *testing.T) {
	body := []byte(`{"model":"m",  "x": [1, 2]}`)
	p := For(true, "openai", "m", []Rule{{Remove: []string{"absent"}, Cap: map[string]float64{"x": 1}}})
	out, err := p.Body(body)
	if err != nil || string(out) != string(body) {
		t.Fatalf("%s, %v", out, err)
	}
	// A member on the way that is not an object stays.
	out, err = For(true, "openai", "m", []Rule{{Set: map[string]jsontext.Value{"x.y": jsontext.Value(`1`)}}}).Body(body)
	if err != nil || string(out) != string(body) {
		t.Fatalf("%s, %v", out, err)
	}
	if _, err := p.Body([]byte(`{"a":`)); err == nil {
		t.Error("invalid JSON accepted")
	}
}

func TestFor(t *testing.T) {
	route := []Rule{
		{Models: []string{"claude-*"}, AutoCache: new(false)},
		{Dialects: []string{"openai"}, Headers: map[string]string{"X-A": "1"}},
	}
	provider := []Rule{{Models: []string{"Claude-Opus*"}, AutoCache: new(true), Headers: map[string]string{"X-A": "2", "X-B": ""}}}
	p := For(true, "anthropic", "claude-sonnet-4", route, provider)
	if p.AutoCache || p.Rules() != 1 {
		t.Errorf("sonnet: %+v", p)
	}
	p = For(true, "anthropic", "claude-opus-4", route, provider)
	if !p.AutoCache || p.Rules() != 2 {
		t.Errorf("opus: %+v", p)
	}
	if h := p.Headers(); len(h) != 2 || h[0] != (Header{"X-A", "2"}) || h[1] != (Header{"X-B", ""}) {
		t.Errorf("headers %v", h)
	}
	if p := For(false, "openai", "gpt-5", route, provider); p.AutoCache || p.Rules() != 1 || p.Empty() {
		t.Errorf("gpt: %+v", p)
	}
}

func TestValidate(t *testing.T) {
	good := []Rule{{Models: []string{"gpt-*"}, Dialects: []string{"openai", "rerank"}, Set: map[string]jsontext.Value{"reasoning_effort": jsontext.Value(`"high"`)}},
		{AutoCache: new(false)}}
	if err := Validate(good); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Rule{
		"empty":         {},
		"pattern":       {Models: []string{"["}, Remove: []string{"a"}},
		"dialect":       {Dialects: []string{"soap"}, Remove: []string{"a"}},
		"model":         {Set: map[string]jsontext.Value{"model": jsontext.Value(`"x"`)}},
		"stream":        {Remove: []string{"stream"}},
		"stream_option": {Remove: []string{"stream_options.include_usage"}},
		"empty path":    {Remove: []string{"a..b"}},
		"deep":          {Remove: []string{"a.b.c.d.e.f.g.h.i"}},
		"value":         {Default: map[string]jsontext.Value{"a": jsontext.Value(`{`)}},
		"secret":        {Headers: map[string]string{"Authorization": "x"}},
		"header":        {Headers: map[string]string{"A B": "x"}},
		"header value":  {Headers: map[string]string{"A": "x\r\nB: y"}},
		"cap":           {Cap: map[string]float64{"": 1}},
	} {
		if err := Validate([]Rule{r}); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := Validate(make([]Rule, MaxRules+1)); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("too many: %v", err)
	}
}

func TestRuleJSON(t *testing.T) {
	var r Rule
	in := `{"models":["a*"],"set":{"x.y":{"z":[1]}},"cap":{"max_tokens":100},"auto_cache":false}`
	if err := json.Unmarshal([]byte(in), &r); err != nil {
		t.Fatal(err)
	}
	if string(r.Set["x.y"]) != `{"z":[1]}` || r.Cap["max_tokens"] != 100 || r.AutoCache == nil || *r.AutoCache {
		t.Fatalf("%+v", r)
	}
	out, err := json.Marshal(r, json.Deterministic(true))
	if err != nil || string(out) != `{"models":["a*"],"set":{"x.y":{"z":[1]}},"cap":{"max_tokens":100},"auto_cache":false}` {
		t.Fatalf("%s, %v", out, err)
	}
}

func TestPlanCap(t *testing.T) {
	p := For(false, "openai", "m", []Rule{{Cap: map[string]float64{"a": 5, "b": 1}}, {Cap: map[string]float64{"a": 3}}, {Models: []string{"x"}, Cap: map[string]float64{"a": 1}}},
		[]Rule{{Cap: map[string]float64{"a": 4}}})
	for path, want := range map[string]float64{"a": 3, "b": 1, "c": 0} {
		if got, ok := p.Cap(func(n string) bool { return n == path }); got != want || ok != (want > 0) {
			t.Errorf("%s: %v, %t", path, got, ok)
		}
	}
}

func TestPlanNamesMembers(t *testing.T) {
	p := For(false, "openai", "m", []Rule{{Set: map[string]jsontext.Value{"a": jsontext.Value(`1`)}}, {Remove: []string{"b", "c.d"}}})
	for path, want := range map[string]bool{"a": false, "b": true, "b.x": true, "bx": false, "c": false, "c.d": true} {
		if p.Removes(path) != want || p.Sets(path) != (path == "a") {
			t.Errorf("%s: removes %t, sets %t", path, p.Removes(path), p.Sets(path))
		}
	}
}
