package safety

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/safety"
)

func engine(t testing.TB, p safety.Policy) *Engine {
	t.Helper()
	if p.Name == "" {
		p.Name = "test"
	}
	p.ID = uuid.NewV7()
	p.CheckRequest, p.CheckResponse = true, true
	e, err := Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func masking(t testing.TB) *Engine {
	return engine(t, safety.Policy{
		Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionMask, safety.DetectPhone: safety.ActionMask,
			safety.DetectBankCard: safety.ActionMask, safety.DetectAPIKey: safety.ActionMask, safety.DetectChinaID: safety.ActionLog},
		WordLists: []safety.WordList{
			{Name: "words", Action: safety.ActionMask, Words: []string{"敏感词", "rape", "secret plan"}, Allow: []string{"grape"}},
			{Name: "whole", Action: safety.ActionMask, Words: []string{"sex"}, WholeWords: true},
		},
	})
}

func TestText(t *testing.T) {
	g := NewGuard(safety.StageRequest, []*Engine{masking(t)})
	for in, want := range map[string]string{
		"mail a@b.com now":     "mail ******* now",
		"这是 敏 感 词 吧":           "这是 ***** 吧",
		"grapes, rape":         "grapes, ****",
		"Essex sex":            "Essex ***",
		"11010519491231002X":   "11010519491231002X",
		"nothing to see here":  "nothing to see here",
		"4111 1111 1111 1111.": "*******************.",
	} {
		if got, err := g.Text(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	want := []safety.Finding{}
	for _, f := range g.Findings() {
		if f.Policy != "test" || f.Stage != safety.StageRequest || f.Count == 0 {
			t.Errorf("finding %+v", f)
		}
		want = append(want, f)
	}
	if len(want) != 5 {
		t.Errorf("findings = %+v", want)
	}
}

func TestBlockWins(t *testing.T) {
	mask := engine(t, safety.Policy{Name: "a", Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionMask}})
	block := engine(t, safety.Policy{Name: "b", Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionBlock}})
	g := NewGuard(safety.StageRequest, []*Engine{mask, block})
	if out, err := g.Text("a@b.com"); !errors.Is(err, ErrBlocked) || out != "" {
		t.Errorf("%q %v", out, err)
	}
	if n := len(g.Findings()); n != 2 {
		t.Errorf("%d findings", n)
	}
	f := NewGuard(safety.StageResponse, []*Engine{block}).Filter()
	if out, err := f.Push("the address is a@b", false); err != nil || out != "the address is " {
		t.Errorf("%q %v", out, err)
	}
	if out, err := f.Push(".com and more", false); !errors.Is(err, ErrBlocked) || out != "" {
		t.Errorf("%q %v", out, err)
	}
}

func TestGuardOnlyWhenChecked(t *testing.T) {
	p := safety.Policy{Name: "p", CheckRequest: true, Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionBlock}}
	e, err := Compile(p)
	if err != nil {
		t.Fatal(err)
	}
	if NewGuard(safety.StageResponse, []*Engine{e}) != nil {
		t.Error("a request policy checks responses")
	}
	p.Disabled = true
	if e, err = Compile(p); err != nil || NewGuard(safety.StageRequest, []*Engine{e}) != nil {
		t.Errorf("a disabled policy checks (%v)", err)
	}
	var none *Guard
	if out, err := none.Text("a@b.com"); out != "a@b.com" || err != nil || none.Findings() != nil {
		t.Errorf("%q %v", out, err)
	}
	if out, err := none.JSON([]byte("not json")); string(out) != "not json" || err != nil {
		t.Errorf("%q %v", out, err)
	}
	if out, err := none.Arguments("x"); out != "x" || err != nil {
		t.Errorf("%q %v", out, err)
	}
	if _, err := Compile(safety.Policy{Name: "p", CheckRequest: true, WordLists: []safety.WordList{{Name: "l", Action: safety.ActionLog, Words: []string{"..."}}}}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("a word of punctuation: %v", err)
	}
}

// push runs text through a filter in the given pieces.
func push(g *Guard, pieces []string) (string, error) {
	f := g.Filter()
	var b strings.Builder
	for _, p := range pieces {
		out, err := f.Push(p, false)
		if err != nil {
			return b.String(), err
		}
		b.WriteString(out)
	}
	out, err := f.Push("", true)
	b.WriteString(out)
	return b.String(), err
}

// TestFilterEqualsText splits texts at every place, and at random ones,
// and wants what checking the whole text gives, with as many findings.
func TestFilterEqualsText(t *testing.T) {
	e := masking(t)
	texts := []string{
		"write to jane@example.com or call +86 138-0013-8000, card 4111 1111 1111 1111.",
		"敏感词敏 感 词，grape rape grapes; sex Essex sexy sex",
		"id 11010519491231002X and 110105194912310021, key sk-abcdef0123456789abcdef0123456789 end",
		"-----BEGIN PRIVATE KEY-----\nabc\ndef 13800138000\n-----END PRIVATE KEY-----\nafter a@b.com",
		"-----BEGIN PRIVATE KEY----- never ended a@b.com",
		"s e c r e t   p l a n... secret, plan; secretplanet",
		"1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30",
		"(415) 555-0123(415) 555-0123 415.555.0123x 0571-87654321",
		"a@b.co@c.org a@b.comb@c.org _@_ ...a@b.com...",
	}
	check := func(text string, pieces []string) {
		t.Helper()
		whole := NewGuard(safety.StageResponse, []*Engine{e})
		want, err := whole.Text(text)
		if err != nil {
			t.Fatal(err)
		}
		parts := NewGuard(safety.StageResponse, []*Engine{e})
		got, err := push(parts, pieces)
		if err != nil || got != want {
			t.Fatalf("%q in %q:\n%q, want\n%q (%v)", text, pieces, got, want, err)
		}
		count := func(g *Guard) (n int) {
			for _, f := range g.Findings() {
				n += f.Count
			}
			return n
		}
		if count(parts) != count(whole) {
			t.Fatalf("%q in %q: %v, want %v", text, pieces, parts.Findings(), whole.Findings())
		}
	}
	for _, text := range texts {
		runes := []rune(text)
		for i := range runes {
			check(text, []string{string(runes[:i]), string(runes[i:])})
		}
		single := make([]string, len(runes))
		for i, r := range runes {
			single[i] = string(r)
		}
		check(text, single)
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	words := strings.Fields(strings.Join(texts, " "))
	for range 3000 {
		var b strings.Builder
		for range 1 + rnd.IntN(12) {
			b.WriteString(words[rnd.IntN(len(words))])
			b.WriteString([]string{" ", "", ", ", "\n"}[rnd.IntN(4)])
		}
		runes := []rune(b.String())
		var pieces []string
		for len(runes) > 0 {
			n := min(1+rnd.IntN(9), len(runes))
			pieces = append(pieces, string(runes[:n]))
			runes = runes[n:]
		}
		check(b.String(), pieces)
	}
}

func TestFilterReleases(t *testing.T) {
	f := NewGuard(safety.StageResponse, []*Engine{engine(t, safety.Policy{Detectors: map[string]safety.Action{
		safety.DetectEmail: safety.ActionMask, safety.DetectPhone: safety.ActionMask}})}).Filter()
	for _, c := range []struct{ in, out string }{
		{"Hello", ""}, {" world", "Hello "}, {". ", "world. "}, {"你好", "你好"}, {"", ""}, {"12", ""}, {"3 apples ", "123 apples "},
	} {
		if out, err := f.Push(c.in, false); err != nil || out != c.out {
			t.Errorf("%q: %q %v, want %q", c.in, out, err, c.out)
		}
	}
	// What never closes is not held forever.
	long := strings.Repeat("a", maxHeld+1)
	if out, err := f.Push(long, false); err != nil || out != long {
		t.Errorf("held %d bytes of %d, %v", len(long)-len(out), len(long), err)
	}
	if out, err := f.Push("b", true); err != nil || out != "b" {
		t.Errorf("%q %v", out, err)
	}
}

func FuzzFilter(f *testing.F) {
	f.Add("a@b.com 13800138000", uint64(1))
	f.Add("敏感词 -----BEGIN PRIVATE KEY-----", uint64(2))
	e := masking(f)
	f.Fuzz(func(t *testing.T, text string, seed uint64) {
		text = strings.ToValidUTF8(text, "?")
		if len(text) > maxHeld {
			return
		}
		want, err := NewGuard(safety.StageResponse, []*Engine{e}).Text(text)
		if err != nil {
			t.Fatal(err)
		}
		rnd := rand.New(rand.NewPCG(seed, 0))
		var pieces []string
		for r := []rune(text); len(r) > 0; {
			n := min(1+rnd.IntN(5), len(r))
			pieces, r = append(pieces, string(r[:n])), r[n:]
		}
		got, err := push(NewGuard(safety.StageResponse, []*Engine{e}), pieces)
		if err != nil || got != want {
			t.Fatalf("%q in %q:\n%q, want\n%q (%v)", text, pieces, got, want, err)
		}
	})
}

func TestJSON(t *testing.T) {
	e := engine(t, safety.Policy{Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionMask, safety.DetectBankCard: safety.ActionMask}})
	for _, c := range []struct{ name, stage, in, want string }{
		{"chat", safety.StageRequest,
			`{"model":"a@b.com", "messages":[{"role":"user","content":"I am a@b.com"},{"role":"user","content":[{"type":"text","text":"\u0061@b.com"},{"type":"image_url","image_url":{"url":"data:image/png;base64,a@b.com"}}]}]}`,
			`{"model":"a@b.com", "messages":[{"role":"user","content":"I am *******"},{"role":"user","content":[{"type":"text","text":"*******"},{"type":"image_url","image_url":{"url":"data:image/png;base64,a@b.com"}}]}]}`},
		{"arguments in a string", safety.StageRequest,
			`{"tool_calls":[{"id":"a@b.com","function":{"name":"f","arguments":"{\"id\":\"a@b.com\",\"card\":4111111111111111,\"n\":12}"}}]}`,
			`{"tool_calls":[{"id":"a@b.com","function":{"name":"f","arguments":"{\"id\":\"*******\",\"card\":\"****************\",\"n\":12}"}}]}`},
		{"broken arguments", safety.StageRequest, `{"arguments":"{\"to\":\"a@b.com"}`, `{"arguments":"{\"to\":\"*******"}`},
		{"tool input", safety.StageRequest, `{"type":"tool_use","input":{"name":"a@b.com"}}`, `{"type":"tool_use","input":{"name":"*******"}}`},
		{"responses input", safety.StageRequest, `{"input":[{"role":"user","id":"a@b.com","content":"a@b.com"}],"seed":4111111111111111}`, `{"input":[{"role":"user","id":"a@b.com","content":"*******"}],"seed":4111111111111111}`},
		{"gemini", safety.StageRequest, `{"contents":[{"parts":[{"text":"a@b.com"},{"inlineData":{"mimeType":"x","data":"a@b.com"}},{"functionResponse":{"name":"f","response":{"model":"a@b.com"}}}]}]}`,
			`{"contents":[{"parts":[{"text":"*******"},{"inlineData":{"mimeType":"x","data":"a@b.com"}},{"functionResponse":{"name":"f","response":{"model":"*******"}}}]}]}`},
		{"plain text document", safety.StageRequest, `{"type":"document","source":{"type":"text","media_type":"text/plain","data":"I am a@b.com"}}`, `{"type":"document","source":{"type":"text","media_type":"text/plain","data":"I am *******"}}`},
		{"type after the text", safety.StageRequest, `{"source":{"data":"a@b.com","type":"text"}}`, `{"source":{"data":"*******","type":"text"}}`},
		{"encoded document", safety.StageRequest, `{"source":{"type":"base64","media_type":"application/pdf","data":"a@b.com"}}`, `{"source":{"type":"base64","media_type":"application/pdf","data":"a@b.com"}}`},
		{"signed reasoning", safety.StageRequest, `{"type":"thinking","thinking":"a@b.com","signature":"s"}`, `{"type":"thinking","thinking":"a@b.com","signature":"s"}`},
		{"reasoning", safety.StageResponse, `{"type":"thinking","thinking":"a@b.com","signature":"s"}`, `{"type":"thinking","thinking":"*******","signature":"s"}`},
		{"probabilities", safety.StageResponse, `{"choices":[{"message":{"content":"a@b.com"},"logprobs":{"content":[{"token":"a@"}]}},{"logprobs":[1]}]}`,
			`{"choices":[{"message":{"content":"*******"},"logprobs":null},{"logprobs":[]}]}`},
		{"probabilities kept", safety.StageResponse, `{"content":"x","logprobs":{"token":"x"}}`, `{"content":"x","logprobs":{"token":"x"}}`},
		{"duplicate members", safety.StageRequest, `{"content":"a@b.com","content":"b@b.com"}`, `{"content":"*******","content":"*******"}`},
	} {
		out, err := NewGuard(c.stage, []*Engine{e}).JSON([]byte(c.in))
		if err != nil || string(out) != c.want {
			t.Errorf("%s:\n%s, want\n%s (%v)", c.name, out, c.want, err)
		}
	}
	g := NewGuard(safety.StageRequest, []*Engine{e})
	for _, bad := range []string{``, `{`, `{"a":1} 2`, `{"a":[1,}`, `[1`, `{"a"`} {
		if _, err := g.JSON([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	texts, err := Texts([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"}],"arguments":"{\"q\":\"there\"}","n":3}`))
	if err != nil || !slices.Equal(texts, []string{"hi", "there"}) {
		t.Errorf("%q %v", texts, err)
	}
	block := engine(t, safety.Policy{Detectors: map[string]safety.Action{safety.DetectEmail: safety.ActionBlock}})
	if _, err := NewGuard(safety.StageRequest, []*Engine{block}).JSON([]byte(`{"arguments":"{\"q\":\"a@b.com\"}"}`)); !errors.Is(err, ErrBlocked) {
		t.Errorf("nested block: %v", err)
	}
	if _, err := NewGuard(safety.StageRequest, []*Engine{block}).JSON([]byte(`{"type":"thinking","thinking":"a@b.com"}`)); !errors.Is(err, ErrBlocked) {
		t.Errorf("signed reasoning passes a block: %v", err)
	}
}

func BenchmarkJSON(b *testing.B) {
	g := NewGuard(safety.StageRequest, []*Engine{masking(b)})
	body := []byte(`{"messages":[{"role":"user","content":"` + strings.Repeat("The quick brown fox jumps over the lazy dog, 12 times. 你好世界。", 2000) + `"}]}`)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		if _, err := g.JSON(body); err != nil {
			b.Fatal(err)
		}
	}
}
