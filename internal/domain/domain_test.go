package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestValidation(t *testing.T) {
	ok := []interface{ Validate() error }{
		&access.Member{Name: "a", Role: access.RoleMember},
		&access.Project{Name: "p"},
		&access.Key{Allowed: []string{"claude-*"}},
		&upstream.Provider{Name: "p", Endpoints: map[string]string{"openai": "https://x"}, Headers: map[string]string{"X-Team": "a"}},
		&upstream.Provider{Name: "p", Preset: "bedrock", Options: map[string]string{"region": "us-east-1", "platform": "bedrock"}},
		&routing.Route{Name: "r", Targets: []routing.Target{{Provider: "p", Model: "m"}}},
		&routing.Route{Name: "r", Kind: routing.KindRerank, Targets: []routing.Target{{Provider: "p", Model: "m"}}},
		&routing.Route{Name: "r", Kind: routing.KindTranscription, Targets: []routing.Target{{Provider: "p", Model: "whisper-1"}}},
		&routing.Route{Name: "r", Kind: routing.KindSpeech, Targets: []routing.Target{{Provider: "p", Model: "tts-1"}}},
		&routing.Route{Name: "r", Kind: routing.KindImage, Targets: []routing.Target{{Provider: "p", Model: "gpt-image"}}},
		&upstream.Provider{Name: "p", Endpoints: map[string]string{"rerank": "https://x/v1"}},
		&upstream.Provider{Name: "p", Endpoints: map[string]string{"decisions": "https://x/v1"}},
		&routing.Model{Name: "m", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1}}},
		&spend.Budget{Subject: "member:x", Limits: []spend.Limit{{Window: "day", Max: 1}, {Window: "week", Max: 1}, {Window: "month", Max: 1}, {Window: "5h", Max: 1}}},
	}
	for _, v := range ok {
		if err := v.Validate(); err != nil {
			t.Errorf("%T: %v", v, err)
		}
	}
	bad := []interface{ Validate() error }{
		&access.Member{Name: " ", Role: access.RoleMember},
		&access.Member{Name: "a", Role: "king"},
		&access.Member{Name: string(make([]byte, 200)), Role: access.RoleMember},
		&access.Project{},
		&access.Key{Allowed: []string{"["}},
		&access.Key{Allowed: []string{""}},
		&access.Key{RPM: -1},
		&upstream.Provider{Name: "a/b"},
		&upstream.Provider{Name: ""},
		&upstream.Provider{Name: "p", Endpoints: map[string]string{"cobol": "https://x"}},
		&upstream.Provider{Name: "p", Endpoints: map[string]string{"openai": "ftp://x"}},
		&upstream.Provider{Name: "p", Headers: map[string]string{"authorization": "x"}},
		&upstream.Provider{Name: "p", Headers: map[string]string{"Api-Key": "x"}},
		&upstream.Provider{Name: "p", Options: map[string]string{"zone": "x"}},
		&upstream.Provider{Name: "p", Options: map[string]string{"region": "us/east"}},
		&upstream.Provider{Name: "p", Options: map[string]string{"platform": "heroku"}},
		&routing.Route{Name: "a/b", Targets: []routing.Target{{Provider: "p", Model: "m"}}},
		&routing.Route{Name: "r"},
		&routing.Route{Name: "r", Kind: "video", Targets: []routing.Target{{Provider: "p", Model: "m"}}},
		&upstream.Provider{Name: "p", Endpoints: map[string]string{"audio": "https://x/v1"}},
		&routing.Route{Name: "r", Strategy: "random", Targets: []routing.Target{{Provider: "p", Model: "m"}}},
		&routing.Route{Name: "r", Targets: []routing.Target{{Provider: "p"}}},
		&routing.Route{Name: "r", Targets: []routing.Target{{Provider: "p", Model: "m", Weight: -1}}},
		&routing.Route{Name: "r", Targets: []routing.Target{{Provider: "p", Model: "m", Weight: routing.MaxWeight + 1}}},
		&routing.Route{Name: ""},
		&routing.Model{Name: ""},
		&routing.Model{Name: "m", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: -1}}},
		&spend.Budget{Subject: "x"},
		&spend.Budget{Subject: "planet:x"},
		&spend.Budget{Subject: "key:"},
		&spend.Budget{Subject: "key:a", Limits: []spend.Limit{{Window: "1s", Max: 1}}},
		&spend.Budget{Subject: "key:a", Limits: []spend.Limit{{Window: "day", Max: 0}}},
	}
	for _, v := range bad {
		if err := v.Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%T %+v: %v", v, v, err)
		}
	}
	r := routing.Route{Name: "r", Targets: []routing.Target{{Provider: "p", Model: "m"}}}
	_ = r.Validate()
	if r.Strategy != routing.StrategyPriority {
		t.Errorf("default strategy %q", r.Strategy)
	}
	var fe *domain.FieldError
	if err := domain.Invalid("f", "m"); !errors.As(err, &fe) || err.Error() != "f: m" {
		t.Errorf("%v", err)
	}
}

func TestRouteKind(t *testing.T) {
	r := routing.Route{Name: "r", Targets: []routing.Target{{Provider: "p", Model: "m"}}}
	if !r.Is(routing.KindChat) || r.Is(routing.KindEmbedding) {
		t.Error("an unset kind is chat")
	}
	if err := r.Validate(); err != nil || r.Kind != routing.KindChat {
		t.Errorf("default kind %q, %v", r.Kind, err)
	}
	r.Kind = routing.KindEmbedding
	if !r.Is(routing.KindEmbedding) || r.Is(routing.KindChat) {
		t.Error("embedding kind")
	}
}

func TestKey(t *testing.T) {
	k := access.Key{Allowed: []string{"Claude-*", "gpt-5"}}
	for name, want := range map[string]bool{"claude-sonnet": true, "GPT-5": true, "gpt-4": false} {
		if k.Allows(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
	if !(&access.Key{}).Allows("anything") {
		t.Error("empty allow list refuses")
	}
	now := time.Now()
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	if !(&access.Key{ExpiresAt: &future}).Usable(now) || (&access.Key{ExpiresAt: &past}).Usable(now) || (&access.Key{RevokedAt: &past}).Usable(now) {
		t.Error("Usable")
	}
}

func TestBudget(t *testing.T) {
	b := spend.Budget{Subject: spend.Subject(spend.SubjectMember, uuid.NewV7().String()), Limits: []spend.Limit{{Window: "day", Max: 5}, {Window: "bogus", Max: 1}, {Window: "2h", Max: 3}}}
	limits := b.BudgetLimits()
	if len(limits) != 2 || limits[0].Window != budget.Day || limits[1].Window != budget.Rolling(2*time.Hour) || limits[1].Max != 3 {
		t.Errorf("%+v", limits)
	}
}

func TestCredentialPool(t *testing.T) {
	for _, c := range []upstream.Credential{
		{Label: "", Secret: "s"}, {Label: "a/b", Secret: "s"}, {Label: "a|b", Secret: "s"}, {Label: "a"}, {Label: "a", Secret: "s", Weight: -1},
		{Label: "a", Secret: "s", Weight: upstream.MaxWeight + 1},
	} {
		if err := c.Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if err := (&upstream.Credential{Label: "a", Secret: "s", Weight: 2}).Validate(); err != nil {
		t.Error(err)
	}
	p := upstream.Provider{ID: uuid.NewV7(), Credential: "sk"}
	if pool := p.Pool(); len(pool) != 1 || pool[0].ID != p.ID || pool[0].Label != upstream.DefaultCredential || p.FirstSecret() != "sk" {
		t.Errorf("pool of a credential: %+v", pool)
	}
	p.Credentials = []upstream.Credential{{Secret: "off", Disabled: true}, {Secret: "on"}}
	if len(p.Pool()) != 2 || p.FirstSecret() != "on" {
		t.Errorf("pool %+v, first %q", p.Pool(), p.FirstSecret())
	}
	p.Credentials = p.Credentials[:1]
	if p.FirstSecret() != "off" {
		t.Errorf("first of a disabled pool: %q", p.FirstSecret())
	}
	if (&upstream.Provider{}).FirstSecret() != "" {
		t.Error("secret of an empty pool")
	}
}

func TestRouteTargets(t *testing.T) {
	ok := routing.Route{Name: "m", Strategy: routing.StrategyPriority, Targets: []routing.Target{{Route: "pool"}, {Provider: "p", Model: "x"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tg := range []routing.Target{{Route: "pool", Provider: "p"}, {Route: "pool", Model: "x"}, {Route: "M"}, {Provider: "p"}} {
		r := routing.Route{Name: "m", Strategy: routing.StrategyPriority, Targets: []routing.Target{tg}}
		if err := r.Validate(); err == nil {
			t.Errorf("%+v passed", tg)
		}
	}
}

func TestNesting(t *testing.T) {
	routes := map[string]*routing.Route{}
	add := func(name string, kind string, to ...string) *routing.Route {
		r := &routing.Route{Name: name, Kind: kind}
		for _, n := range to {
			r.Targets = append(r.Targets, routing.Target{Route: n})
		}
		r.Targets = append(r.Targets, routing.Target{Provider: "p", Model: "x"})
		routes[strings.ToLower(name)] = r
		return r
	}
	d := add("D", "")
	c := add("c", "", "d")
	b := add("b", "", "c")
	a := add("a", "", "b")
	for _, r := range []*routing.Route{a, b, c, d} {
		if err := routing.Nesting(r, routes); err != nil {
			t.Errorf("%s: %v", r.Name, err)
		}
	}
	top := add("top", "", "a")
	if err := routing.Nesting(top, routes); err == nil || !strings.Contains(err.Error(), "4 levels") {
		t.Errorf("too deep: %v", err)
	}
	d.Targets = append(d.Targets, routing.Target{Route: "b"})
	if err := routing.Nesting(a, routes); err == nil || !strings.Contains(err.Error(), "leads back") {
		t.Errorf("cycle: %v", err)
	}
	if err := routing.Nesting(add("e", "", "nope"), routes); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing: %v", err)
	}
	if err := routing.Nesting(add("f", routing.KindEmbedding, "c"), routes); err == nil || !strings.Contains(err.Error(), "of kind chat, not embedding") {
		t.Errorf("kind: %v", err)
	}
}

func TestViolation(t *testing.T) {
	err := domain.Violation("you cannot delete yourself")
	if !errors.Is(err, domain.ErrInvalid) || err.Error() != "you cannot delete yourself" {
		t.Errorf("violation %v", err)
	}
	if _, ok := errors.AsType[*domain.FieldError](err); ok {
		t.Error("a violation names a field")
	}
}

func TestValidateEndUser(t *testing.T) {
	for _, ok := range []string{"1", "0193f2c4-7a", "org/7:u~!", strings.Repeat("x", domain.MaxEndUser)} {
		if err := domain.ValidateEndUser("f", ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", " ", "a b", "a\n", "\x7f", "é", "\xff", strings.Repeat("x", domain.MaxEndUser+1)} {
		if err := domain.ValidateEndUser("f", bad); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
