package core

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"
)

func TestValidation(t *testing.T) {
	ok := []interface{ Validate() error }{
		&Member{Name: "a", Role: RoleMember},
		&Project{Name: "p"},
		&Key{Allowed: []string{"claude-*"}},
		&Provider{Name: "p", Endpoints: map[string]string{"openai": "https://x"}, Headers: map[string]string{"X-Team": "a"}},
		&Provider{Name: "p", Preset: "bedrock", Options: map[string]string{"region": "us-east-1", "platform": "bedrock"}},
		&Route{Name: "r", Targets: []Target{{Provider: "p", Model: "m"}}},
		&Route{Name: "r", Kind: KindRerank, Targets: []Target{{Provider: "p", Model: "m"}}},
		&Provider{Name: "p", Endpoints: map[string]string{"rerank": "https://x/v1"}},
		&Model{Name: "m", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1}}},
		&Budget{Subject: "member:x", Limits: []Limit{{Window: "day", Max: 1}, {Window: "week", Max: 1}, {Window: "month", Max: 1}, {Window: "5h", Max: 1}}},
	}
	for _, v := range ok {
		if err := v.Validate(); err != nil {
			t.Errorf("%T: %v", v, err)
		}
	}
	bad := []interface{ Validate() error }{
		&Member{Name: " ", Role: RoleMember},
		&Member{Name: "a", Role: "king"},
		&Member{Name: string(make([]byte, 200)), Role: RoleMember},
		&Project{},
		&Key{Allowed: []string{"["}},
		&Key{Allowed: []string{""}},
		&Key{RPM: -1},
		&Provider{Name: "a/b"},
		&Provider{Name: ""},
		&Provider{Name: "p", Endpoints: map[string]string{"cobol": "https://x"}},
		&Provider{Name: "p", Endpoints: map[string]string{"openai": "ftp://x"}},
		&Provider{Name: "p", Headers: map[string]string{"authorization": "x"}},
		&Provider{Name: "p", Headers: map[string]string{"Api-Key": "x"}},
		&Provider{Name: "p", Options: map[string]string{"zone": "x"}},
		&Provider{Name: "p", Options: map[string]string{"region": "us/east"}},
		&Provider{Name: "p", Options: map[string]string{"platform": "heroku"}},
		&Route{Name: "a/b", Targets: []Target{{Provider: "p", Model: "m"}}},
		&Route{Name: "r"},
		&Route{Name: "r", Kind: "image", Targets: []Target{{Provider: "p", Model: "m"}}},
		&Provider{Name: "p", Endpoints: map[string]string{"audio": "https://x/v1"}},
		&Route{Name: "r", Strategy: "random", Targets: []Target{{Provider: "p", Model: "m"}}},
		&Route{Name: "r", Targets: []Target{{Provider: "p"}}},
		&Route{Name: "r", Targets: []Target{{Provider: "p", Model: "m", Weight: -1}}},
		&Route{Name: ""},
		&Model{Name: ""},
		&Model{Name: "m", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: -1}}},
		&Budget{Subject: "x"},
		&Budget{Subject: "planet:x"},
		&Budget{Subject: "key:"},
		&Budget{Subject: "key:a", Limits: []Limit{{Window: "1s", Max: 1}}},
		&Budget{Subject: "key:a", Limits: []Limit{{Window: "day", Max: 0}}},
	}
	for _, v := range bad {
		if err := v.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%T %+v: %v", v, v, err)
		}
	}
	r := Route{Name: "r", Targets: []Target{{Provider: "p", Model: "m"}}}
	_ = r.Validate()
	if r.Strategy != StrategyPriority {
		t.Errorf("default strategy %q", r.Strategy)
	}
	var fe *FieldError
	if err := Invalid("f", "m"); !errors.As(err, &fe) || err.Error() != "f: m" {
		t.Errorf("%v", err)
	}
}

func TestRouteKind(t *testing.T) {
	r := Route{Name: "r", Targets: []Target{{Provider: "p", Model: "m"}}}
	if !r.Is(KindChat) || r.Is(KindEmbedding) {
		t.Error("an unset kind is chat")
	}
	if err := r.Validate(); err != nil || r.Kind != KindChat {
		t.Errorf("default kind %q, %v", r.Kind, err)
	}
	r.Kind = KindEmbedding
	if !r.Is(KindEmbedding) || r.Is(KindChat) {
		t.Error("embedding kind")
	}
}

func TestKey(t *testing.T) {
	k := Key{Allowed: []string{"Claude-*", "gpt-5"}}
	for name, want := range map[string]bool{"claude-sonnet": true, "GPT-5": true, "gpt-4": false} {
		if k.Allows(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
	if !(&Key{}).Allows("anything") {
		t.Error("empty allow list refuses")
	}
	now := time.Now()
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	if !(&Key{ExpiresAt: &future}).Usable(now) || (&Key{ExpiresAt: &past}).Usable(now) || (&Key{RevokedAt: &past}).Usable(now) {
		t.Error("Usable")
	}
}

func TestBudget(t *testing.T) {
	b := Budget{Subject: Subject(SubjectMember, uuid.NewV7().String()), Limits: []Limit{{Window: "day", Max: 5}, {Window: "bogus", Max: 1}, {Window: "2h", Max: 3}}}
	limits := b.BudgetLimits()
	if len(limits) != 2 || limits[0].Window != budget.Day || limits[1].Window != budget.Rolling(2*time.Hour) || limits[1].Max != 3 {
		t.Errorf("%+v", limits)
	}
}

func TestCredentialPool(t *testing.T) {
	for _, c := range []Credential{
		{Label: "", Secret: "s"}, {Label: "a/b", Secret: "s"}, {Label: "a|b", Secret: "s"}, {Label: "a"}, {Label: "a", Secret: "s", Weight: -1},
	} {
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if err := (&Credential{Label: "a", Secret: "s", Weight: 2}).Validate(); err != nil {
		t.Error(err)
	}
	p := Provider{ID: uuid.NewV7(), Credential: "sk"}
	if pool := p.Pool(); len(pool) != 1 || pool[0].ID != p.ID || pool[0].Label != DefaultCredential || p.FirstSecret() != "sk" {
		t.Errorf("pool of a credential: %+v", pool)
	}
	p.Credentials = []Credential{{Secret: "off", Disabled: true}, {Secret: "on"}}
	if len(p.Pool()) != 2 || p.FirstSecret() != "on" {
		t.Errorf("pool %+v, first %q", p.Pool(), p.FirstSecret())
	}
	p.Credentials = p.Credentials[:1]
	if p.FirstSecret() != "off" {
		t.Errorf("first of a disabled pool: %q", p.FirstSecret())
	}
	if (&Provider{}).FirstSecret() != "" {
		t.Error("secret of an empty pool")
	}
}
