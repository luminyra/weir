package safety

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain"
)

func TestDetect(t *testing.T) {
	const pem = "-----BEGIN RSA PRIVATE KEY-----\nMIIB\n-----END RSA PRIVATE KEY-----"
	for _, c := range []struct {
		detector, text string
		want           []string
	}{
		{DetectEmail, "write to jane.doe+x@mail.example.com, or not", []string{"jane.doe+x@mail.example.com"}},
		{DetectEmail, "联系我a@b.cn。谢谢", []string{"a@b.cn"}},
		{DetectEmail, "user@localhost @handle a@1.2 x@.com x@a..com", nil},
		{DetectEmail, "<a@example.com>;<b@example.org>.", []string{"a@example.com", "b@example.org"}},
		{DetectPhone, "电话13800138000，或 +86 139-0013-9000", []string{"13800138000", "+86 139-0013-9000"}},
		{DetectPhone, "008613800138000 8613800138000", []string{"008613800138000", "8613800138000"}},
		{DetectPhone, "call (415) 555-0123 or 415-555-0123 or +44 20 7946 0958", []string{"(415) 555-0123", "415-555-0123", "+44 20 7946 0958"}},
		{DetectPhone, "010-12345678 0571-87654321", []string{"010-12345678", "0571-87654321"}},
		{DetectPhone, "order 138001380001, 2026-12-22 10:00, 12345678901, v1.13800138000, x13800138000", nil},
		{DetectChinaID, "身份证11010519491231002X号", []string{"11010519491231002X"}},
		{DetectChinaID, "11010519491231002x", []string{"11010519491231002x"}},
		{DetectChinaID, "110105194912310021 11010519491331002X 911010519491231002X", nil},
		{DetectBankCard, "4111 1111 1111 1111, 5500-0000-0000-0004 378282246310005 6222021234567890128", []string{"4111 1111 1111 1111", "5500-0000-0000-0004", "378282246310005", "6222021234567890128"}},
		{DetectBankCard, "4111111111111112 6222021234567890127 0000000000000000 1760000000000", nil},
		{DetectAPIKey, "key sk-proj-abcDEF0123456789abcdef0123.", []string{"sk-proj-abcDEF0123456789abcdef0123"}},
		{DetectAPIKey, "AKIAIOSFODNN7EXAMPLE ghp_0123456789abcdefghijABCDEFGHIJ012345", []string{"AKIAIOSFODNN7EXAMPLE", "ghp_0123456789abcdefghijABCDEFGHIJ012345"}},
		{DetectAPIKey, "a eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcDEF123 b", []string{"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcDEF123"}},
		{DetectAPIKey, "It is eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcDEF123.", []string{"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcDEF123"}},
		{DetectAPIKey, "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0", nil},
		{DetectAPIKey, "x\n" + pem + "\ny", []string{pem}},
		{DetectAPIKey, "sk-learn-compatible-estimators-are-good task-0123456789abcdef0123456789 -----BEGIN CERTIFICATE-----", nil},
		{"unknown", "a@b.com", nil},
	} {
		var got []string
		for _, s := range Detect(nil, c.detector, c.text) {
			got = append(got, c.text[s.Start:s.End])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s in %q: %q, want %q", c.detector, c.text, got, c.want)
		}
	}
}

// A text made of beginnings of keys takes no more than linear time, a
// fraction of a second: anyone with a key can send one. Reading each run
// to its end from every beginning would take minutes.
func TestAPIKeysAreLinear(t *testing.T) {
	for _, piece := range []string{"sk-", "eyJ-", "eyJ.", "xoxb-", "whsec_/", "-----BEGIN "} {
		start := time.Now()
		Detect(nil, DetectAPIKey, strings.Repeat(piece, 1<<20/len(piece)))
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("1 MiB of %q took %v", piece, took)
		}
	}
}

func TestDetectorsNeverPanic(t *testing.T) {
	pieces := []string{"+", "(", "(415", "+8", "-----BEGIN ", "-----BEGIN PRIVATE KEY-----", "@", "a@", "sk-", "eyJ", "1", "86", "0086", "4", "(415)", "+0", "415-", "010", "é"}
	for _, d := range append(slices.Clone(Detectors), "unknown") {
		for _, a := range pieces {
			for _, b := range pieces {
				text := a + b
				for _, s := range Detect(nil, d, text) {
					if s.Start < 0 || s.End > len(text) || s.Start >= s.End {
						t.Errorf("%s in %q: %v", d, text, s)
					}
				}
				if o := Open(d, text); o < 0 || o > len(text) {
					t.Errorf("Open(%s, %q) = %d", d, text, o)
				}
			}
		}
	}
}

func TestPolicyValidate(t *testing.T) {
	good := func() Policy {
		return Policy{Name: "p", CheckRequest: true, Detectors: map[string]Action{DetectEmail: ActionMask},
			WordLists: []WordList{{Name: "ads", Action: ActionBlock, Words: []string{"spam"}}}, Moderation: ActionBlock}
	}
	p := good()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	many := make([]string, MaxWords+1)
	for i := range many {
		many[i] = "w"
	}
	for name, change := range map[string]func(*Policy){
		"name":        func(p *Policy) { p.Name = "" },
		"uuid name":   func(p *Policy) { p.Name = "00000000-0000-4000-8000-000000000001" },
		"slash":       func(p *Policy) { p.Name = "a/b" },
		"direction":   func(p *Policy) { p.CheckRequest = false },
		"empty":       func(p *Policy) { p.Detectors, p.WordLists, p.Moderation = nil, nil, "" },
		"detector":    func(p *Policy) { p.Detectors = map[string]Action{"iban": ActionLog} },
		"action":      func(p *Policy) { p.Detectors[DetectEmail] = "drop" },
		"skipped":     func(p *Policy) { p.Detectors[DetectEmail] = ActionSkipped },
		"list name":   func(p *Policy) { p.WordLists[0].Name = "" },
		"list action": func(p *Policy) { p.WordLists[0].Action = "" },
		"no words":    func(p *Policy) { p.WordLists[0].Words = nil },
		"long word":   func(p *Policy) { p.WordLists[0].Words = []string{strings.Repeat("字", 65)} },
		"many words":  func(p *Policy) { p.WordLists[0].Words = many },
		"same list": func(p *Policy) {
			p.WordLists = append(p.WordLists, WordList{Name: "ADS", Action: ActionLog, Words: []string{"x"}})
		},
		"many lists":   func(p *Policy) { p.WordLists = make([]WordList, MaxWordLists+1) },
		"mask verdict": func(p *Policy) { p.Moderation = ActionMask },
		"moderation":   func(p *Policy) { p.CheckRequest, p.CheckResponse = false, true },
	} {
		p := good()
		change(&p)
		if err := p.Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
