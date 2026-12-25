//go:build integration

package persistence_test

import (
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/persistence/dbtest"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/application/reports"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/mcp"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
)

func TestMembersProjectsKeys(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	m := access.Member{Name: "Alice", Email: "a@example.com", Role: access.RoleAdmin}
	if err := st.CreateMember(ctx, &m); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateMember(ctx, &access.Member{Name: "alice", Role: access.RoleMember}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("duplicate name: %v", err)
	}
	if err := st.CreateMember(ctx, &access.Member{Name: "", Role: access.RoleMember}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("empty name: %v", err)
	}
	got, err := st.MemberByName(ctx, "ALICE")
	if err != nil || got.ID != m.ID || got.Email != "a@example.com" {
		t.Errorf("by name: %+v %v", got, err)
	}
	if n, _ := st.CountAdmins(ctx); n != 1 {
		t.Errorf("admins = %d", n)
	}
	m.Disabled = true
	if err := st.UpdateMember(ctx, &m); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.CountAdmins(ctx); n != 0 {
		t.Errorf("admins after disabling = %d", n)
	}

	p := access.Project{Name: "web"}
	if err := st.CreateProject(ctx, &p); err != nil {
		t.Fatal(err)
	}
	p.Name = "website"
	if err := st.UpdateProject(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if ps, err := st.Projects(ctx); err != nil || len(ps) != 1 || ps[0].Name != "website" {
		t.Errorf("projects %+v %v", ps, err)
	}

	_, rec, _ := seal.GenerateAPIKey("weir")
	k := access.Key{ID: rec.ID, Hash: rec.Hash, Name: "laptop", MemberID: m.ID, ProjectID: &p.ID, Allowed: []string{"claude-*"}, RPM: 60, TPM: 50000}
	if err := st.CreateKey(ctx, &k); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("key of a member who is off: %v", err)
	}
	m.Disabled = false
	if err := st.UpdateMember(ctx, &m); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateKey(ctx, &k); err != nil {
		t.Fatal(err)
	}
	bad := access.Key{ID: "x", MemberID: uuid.NewV7()}
	if err := st.CreateKey(ctx, &bad); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("key of no member: %v", err)
	}
	got2, err := st.Key(ctx, k.ID)
	if err != nil || got2.Hash != rec.Hash || got2.Allowed[0] != "claude-*" || *got2.ProjectID != p.ID || got2.TPM != 50000 {
		t.Errorf("key %+v %v", got2, err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	got2.RevokedAt = &now
	if err := st.UpdateKey(ctx, &got2); err != nil {
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, []string{k.ID}, now); err != nil {
		t.Fatal(err)
	}
	keys, err := st.ApplicationKeys(ctx, &m.ID, nil, page.Query{})
	if err != nil || len(keys.Items) != 1 || keys.Items[0].RevokedAt == nil || keys.Items[0].LastUsedAt == nil {
		t.Errorf("keys %+v %v", keys, err)
	}
	if err := st.TouchKeys(ctx, nil, now); err != nil {
		t.Error(err)
	}
	// Deleting the project keeps the key; deleting the member removes it.
	if err := st.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if k2, _ := st.Key(ctx, k.ID); k2.ProjectID != nil {
		t.Errorf("project kept: %v", k2.ProjectID)
	}
	if err := st.DeleteMember(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Key(ctx, k.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("key after member delete: %v", err)
	}
	if err := st.DeleteMember(ctx, m.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestCredentialPool(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	p := upstream.Provider{Name: "pool", Preset: "openai", Credentials: []upstream.Credential{{Label: "a", Secret: "sk-a"}, {Label: "b", Secret: "sk-b", Weight: 3}}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	bad := upstream.Provider{Name: "both", Preset: "openai", Credential: "x", Credentials: []upstream.Credential{{Label: "a", Secret: "y"}}}
	if err := st.CreateProvider(ctx, &bad); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("credential and credentials: %v", err)
	}
	dup := upstream.Credential{ProviderID: p.ID, Label: "A", Secret: "sk-c"}
	if err := st.CreateCredential(ctx, &dup); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("duplicate label: %v", err)
	}
	orphan := upstream.Credential{ProviderID: uuid.NewV7(), Label: "x", Secret: "sk-x"}
	if err := st.CreateCredential(ctx, &orphan); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("credential of no provider: %v", err)
	}
	list, err := st.Credentials(ctx, p.ID)
	if err != nil || len(list) != 2 || list[0].Label != "a" || list[1].Secret != "sk-b" || list[1].Weight != 3 {
		t.Fatalf("credentials %+v %v", list, err)
	}
	b := list[1]
	if changed, err := st.DisableCredential(ctx, b.ID, "401"); err != nil || !changed {
		t.Errorf("disable %v %v", changed, err)
	}
	if changed, _ := st.DisableCredential(ctx, b.ID, "again"); changed {
		t.Error("disabled twice")
	}
	got, _ := st.Credential(ctx, b.ID)
	if !got.Disabled || got.DisabledBy != upstream.DisabledAuto || got.DisabledReason != "401" {
		t.Errorf("disabled credential %+v", got)
	}
	if changed, err := st.EnableCredential(ctx, b.ID); err != nil || !changed {
		t.Errorf("enable %v %v", changed, err)
	}
	got.Disabled, got.DisabledBy = true, upstream.DisabledAdmin
	if err := st.UpdateCredential(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if changed, _ := st.EnableCredential(ctx, b.ID); changed {
		t.Error("enabled a credential an admin turned off")
	}
	if err := st.DeleteCredential(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	listed, err := st.ProvidersPage(ctx, page.Query{})
	if err != nil || len(listed.Items) != 1 || len(listed.Items[0].Credentials) != 1 || listed.Items[0].Credentials[0].Label != "b" {
		t.Errorf("page %+v %v", listed, err)
	}
}

func TestProvidersSealed(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	p := upstream.Provider{Name: "anthropic-main", Preset: "anthropic", Credential: "sk-ant-secret", Headers: map[string]string{"X-Team": "a"}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	type raw struct {
		Secret string `db:"secret"`
	}
	r, err := db.Get[raw](ctx, "SELECT secret FROM provider_credentials WHERE provider_id = @id", cask.Args{"id": p.ID})
	if err != nil || r.Secret == "sk-ant-secret" || len(r.Secret) < 10 || r.Secret[:6] != "wenc1:" {
		t.Errorf("stored credential %q %v", r.Secret, err)
	}
	got, err := st.Provider(ctx, p.ID)
	if err != nil || got.FirstSecret() != "sk-ant-secret" || got.Credentials[0].Label != upstream.DefaultCredential || got.Headers["X-Team"] != "a" || got.WebSearch != nil {
		t.Errorf("provider %+v %v", got, err)
	}
	got.WebSearch = &upstream.WebSearch{Mode: upstream.WebSearchNative, Adapter: upstream.SearchKimi, Options: map[string]jsontext.Value{"x": jsontext.Value(`1`)}}
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if ws, _ := st.Provider(ctx, p.ID); ws.WebSearch == nil || ws.WebSearch.Adapter != upstream.SearchKimi || string(ws.WebSearch.Options["x"]) != "1" {
		t.Errorf("web search setting %+v", ws.WebSearch)
	}
	changed, err := st.DisableProvider(ctx, p.ID, "401")
	if err != nil || !changed {
		t.Errorf("disable %v %v", changed, err)
	}
	if changed, _ := st.DisableProvider(ctx, p.ID, "again"); changed {
		t.Error("disabled twice")
	}
	got, _ = st.Provider(ctx, p.ID)
	if !got.Disabled || got.DisabledReason != "401" || got.DisabledBy != upstream.DisabledAuto {
		t.Errorf("disabled provider %+v", got)
	}
	// A probe turns on what weir turned off, not what an admin did.
	if changed, err := st.EnableProvider(ctx, p.ID); err != nil || !changed {
		t.Errorf("enable %v %v", changed, err)
	}
	got, _ = st.Provider(ctx, p.ID)
	if got.Disabled || got.DisabledReason != "" || got.DisabledBy != "" {
		t.Errorf("enabled provider %+v", got)
	}
	got.Disabled, got.DisabledBy, got.NoProbe = true, upstream.DisabledAdmin, true
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if changed, _ := st.EnableProvider(ctx, p.ID); changed {
		t.Error("enabled a provider an admin turned off")
	}
	got, _ = st.Provider(ctx, p.ID)
	if !got.NoProbe || got.DisabledBy != upstream.DisabledAdmin {
		t.Errorf("admin-disabled provider %+v", got)
	}
	got.Disabled, got.DisabledReason = false, ""
	got.Options = map[string]string{"region": "us-east-1"}
	got.Rewrite = []rewrite.Rule{{Models: []string{"m*"}, Set: map[string]jsontext.Value{"thinking.type": jsontext.Value(`"enabled"`)}, AutoCache: new(false)}}
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Provider(ctx, p.ID); len(got.Rewrite) != 1 || string(got.Rewrite[0].Set["thinking.type"]) != `"enabled"` || *got.Rewrite[0].AutoCache {
		t.Errorf("rewrite %+v", got.Rewrite)
	}
	cred := got.Credentials[0]
	cred.Secret = "sk-new"
	if err := st.UpdateCredential(ctx, &cred); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Provider(ctx, p.ID); got.Options["region"] != "us-east-1" {
		t.Errorf("options %v", got.Options)
	}

	// Rotation: a store with a new primary key opens the old value and
	// seals it again.
	old := make([]byte, 32)
	tools := mcp.Server{Name: "docs", URL: "https://docs.example.com", Token: "t-old", Headers: map[string]string{"X-Team": "h-old"}}
	if err := st.CreateMCPServer(ctx, &tools); err != nil {
		t.Fatal(err)
	}
	var sealed, headers string
	if err := db.Pool().QueryRowContext(ctx, "SELECT token, headers FROM mcp_servers").Scan(&sealed, &headers); err != nil || strings.Contains(sealed, "t-old") || strings.Contains(headers, "h-old") || strings.Contains(headers, "X-Team") {
		t.Errorf("MCP secrets stored as %q %q %v", sealed, headers, err)
	}
	next := make([]byte, 32)
	next[0] = 1
	ring, _ := safe.NewKeyring(safe.Key{ID: "2", Secret: next}, safe.Key{ID: "1", Secret: old})
	ring = ring.WithScheme("wenc1")
	st2 := persistence.New(db, ring)
	n, err := st2.ResealCredentials(ctx)
	if err != nil || n != 2 {
		t.Fatalf("reseal %d %v", n, err)
	}
	if s, err := st2.MCPServer(ctx, tools.ID); err != nil || s.Token != "t-old" || s.Headers["X-Team"] != "h-old" {
		t.Errorf("MCP server after rotation %+v %v", s, err)
	}
	if n, _ := st2.ResealCredentials(ctx); n != 0 {
		t.Errorf("resealed again: %d", n)
	}
	list, err := st2.Providers(ctx)
	if err != nil || len(list) != 1 || list[0].FirstSecret() != "sk-new" {
		t.Errorf("after rotation %+v %v", list, err)
	}
	// The old keyring alone cannot open it.
	if _, err := st.Providers(ctx); err == nil {
		t.Error("old keyring opened a value sealed with the new key")
	}
	if err := st2.DeleteProvider(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st2.Credential(ctx, cred.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("credential of a deleted provider: %v", err)
	}
	if _, err := st2.Provider(ctx, p.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleted provider: %v", err)
	}
}

func TestRoutesModelsBudgetsAudit(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	r := routing.Route{Name: "claude", Strategy: routing.StrategyPriority, Sticky: true,
		Targets: []routing.Target{{Provider: "a", Model: "m", Priority: 1}, {Provider: "b", Model: "m"}}}
	if err := st.CreateRoute(ctx, &r); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRoute(ctx, &routing.Route{Name: "CLAUDE", Strategy: routing.StrategyPriority, Targets: r.Targets}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("duplicate route: %v", err)
	}
	r.Targets = r.Targets[:1]
	r.Rewrite = []rewrite.Rule{{Remove: []string{"metadata"}, Cap: map[string]float64{"max_tokens": 4096}}}
	r.WebSearch = upstream.WebSearchOff
	if err := st.UpdateRoute(ctx, &r); err != nil {
		t.Fatal(err)
	}
	got, err := st.Route(ctx, r.ID)
	if err != nil || len(got.Targets) != 1 || !got.Sticky || len(got.Rewrite) != 1 || got.Rewrite[0].Cap["max_tokens"] != 4096 || got.WebSearch != upstream.WebSearchOff {
		t.Errorf("route %+v %v", got, err)
	}
	if err := st.DeleteRoute(ctx, r.ID); err != nil {
		t.Fatal(err)
	}

	price := &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: toll.DollarPerMillion}}
	if err := st.PutModel(ctx, &routing.Model{Name: "m", Price: price, ContextWindow: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutModel(ctx, &routing.Model{Name: "m", ContextWindow: 2000}); err != nil {
		t.Fatal(err)
	}
	models, err := st.Models(ctx)
	if err != nil || len(models) != 1 || models[0].ContextWindow != 2000 || models[0].Price != nil {
		t.Errorf("models %+v %v", models, err)
	}
	if err := st.DeleteModel(ctx, "m"); err != nil {
		t.Fatal(err)
	}

	b := spend.Budget{Subject: "member:x", Limits: []spend.Limit{{Window: "month", Max: 100 * toll.Dollar}, {Window: "5h", Max: 5 * toll.Dollar}}}
	if err := st.PutBudget(ctx, &b); err != nil {
		t.Fatal(err)
	}
	gb, err := st.Budget(ctx, "member:x")
	if err != nil || len(gb.Limits) != 2 || gb.Limits[1].Window != "5h" || gb.Limits[0].Max != 100*toll.Dollar {
		t.Errorf("budget %+v %v", gb, err)
	}
	if err := st.PutBudget(ctx, &spend.Budget{Subject: "nobody", Limits: b.Limits}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad subject: %v", err)
	}
	if err := st.DeleteBudget(ctx, "member:x"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Budget(ctx, "member:x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleted budget: %v", err)
	}

	if err := st.Audit(ctx, audit.Entry{ActorKeyID: "k", Action: "create", Resource: "member", ResourceID: "1", Detail: map[string]any{"name": "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Audit(ctx, audit.Entry{Action: "delete", Resource: "member"}); err != nil {
		t.Fatal(err)
	}
	log, err := st.AuditPage(ctx, reports.AuditFilter{}, page.Query{Limit: 1})
	if err != nil || len(log.Items) != 1 || log.Items[0].Action != "delete" || log.Next == "" {
		t.Errorf("audit %+v %v", log, err)
	}
	log, err = st.AuditPage(ctx, reports.AuditFilter{}, page.Query{Limit: 1, After: log.Next})
	if err != nil || len(log.Items) != 1 || log.Items[0].Detail["name"] != "a" || log.Next != "" {
		t.Errorf("audit page 2 %+v %v", log, err)
	}
	if _, err := st.AuditPage(ctx, reports.AuditFilter{}, page.Query{After: "bogus"}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("bad cursor: %v", err)
	}
	if _, err := st.AuditPage(ctx, reports.AuditFilter{}, page.Query{Limit: 1000}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("huge limit: %v", err)
	}
	if err := st.Notify(ctx); err != nil {
		t.Error(err)
	}
}

func TestAuditFilters(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	alice, bob := uuid.NewV7(), uuid.NewV7()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	// One change an hour: alice's and bob's in turn, every third a deletion
	// and every fifth of a key.
	for i := range 60 {
		e := audit.Entry{ActorMemberID: &alice, Action: "update", Resource: "provider", ResourceID: strconv.Itoa(i)}
		if i%2 == 1 {
			e.ActorMemberID = &bob
		}
		if i%3 == 0 {
			e.Action = "delete"
		}
		if i%5 == 0 {
			e.Resource = "key"
		}
		if err := st.Audit(ctx, e); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "UPDATE audit_log SET created_at = @at WHERE resource_id = @id", cask.Args{"at": start.Add(time.Duration(i) * time.Hour), "id": e.ResourceID}); err != nil {
			t.Fatal(err)
		}
	}
	for name, tt := range map[string]struct {
		filter reports.AuditFilter
		keep   func(i int) bool
	}{
		"all":      {reports.AuditFilter{}, func(int) bool { return true }},
		"actor":    {reports.AuditFilter{Actor: &bob}, func(i int) bool { return i%2 == 1 }},
		"action":   {reports.AuditFilter{Action: "delete"}, func(i int) bool { return i%3 == 0 }},
		"resource": {reports.AuditFilter{Resource: "key"}, func(i int) bool { return i%5 == 0 }},
		"days":     {reports.AuditFilter{From: start.Add(10 * time.Hour), To: start.Add(20 * time.Hour)}, func(i int) bool { return i >= 10 && i < 20 }},
		"together": {reports.AuditFilter{Actor: &alice, Action: "delete", Resource: "key", From: start.Add(time.Hour)}, func(i int) bool { return i > 0 && i%30 == 0 }},
		"none":     {reports.AuditFilter{Action: "sync"}, func(int) bool { return false }},
	} {
		var want, got []string
		for i := 59; i >= 0; i-- {
			if tt.keep(i) {
				want = append(want, strconv.Itoa(i))
			}
		}
		for q := (page.Query{Limit: 4}); ; {
			p, err := st.AuditPage(ctx, tt.filter, q)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, e := range p.Items {
				got = append(got, e.ResourceID)
			}
			if q.After = p.Next; p.Next == "" {
				break
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

func TestUsage(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	alice, bob := uuid.NewV7(), uuid.NewV7()
	now := time.Now().UTC()
	recs := []persistence.Usage{
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &alice, KeyID: "k1", Route: "claude", Provider: "a", UpstreamModel: "m1", Status: 200, InputTokens: 10, OutputTokens: 5, ImageInputTokens: 7, ImageOutputTokens: 30, InputImages: 1, OutputImages: 3, Cost: 300, TTFTMillis: 120, DurationMillis: 900, WebSearchCalls: 2},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &alice, KeyID: "k1", Route: "claude", Provider: "a", UpstreamModel: "m1", Status: 429, ErrorKind: "rate_limit", DurationMillis: 5000},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &bob, KeyID: "k2", Route: "gpt", Provider: "b", UpstreamModel: "m2", Status: 200, InputTokens: 1, OutputTokens: 1, Cost: 100, CacheWrite5m: 2, CacheWrite1h: 3},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &bob, KeyID: "k2", Route: "stt", Provider: "b", UpstreamModel: "whisper-1", ClientDialect: "transcription", Status: 200, AudioSeconds: 95, Cost: 9_500_000},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &bob, KeyID: "k2", Route: "tts", Provider: "b", UpstreamModel: "gpt-4o-mini-tts", ClientDialect: "speech", Status: 200, Characters: 40, InputTokens: 12, AudioOutputTokens: 300, AudioSeconds: 4, Cost: 50},
		// Far in the past, in the default partition.
		{ID: uuid.NewV7(), CreatedAt: now.AddDate(-3, 0, 0), MemberID: &bob, KeyID: "k2", Status: 200, Cost: 1000},
	}
	if err := st.InsertUsage(ctx, recs); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertUsage(ctx, nil); err != nil {
		t.Error(err)
	}
	q := reports.UsageQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), By: reports.ByMember}
	rows, err := st.SummarizeUsage(ctx, q)
	if err != nil || len(rows) != 2 || rows[1].Group != alice.String() || rows[1].Requests != 2 || rows[1].Errors != 1 || rows[1].Cost != 300 || rows[1].WebSearchCalls != 2 || rows[1].ImageTokens != 37 || rows[1].OutputImages != 3 ||
		rows[0].AudioSeconds != 99 || rows[0].Characters != 40 {
		t.Errorf("by member %+v %v", rows, err)
	}
	q.By, q.Member = reports.ByModel, &bob
	rows, err = st.SummarizeUsage(ctx, q)
	if err != nil || len(rows) != 3 || rows[0].Group != "whisper-1" || rows[0].AudioSeconds != 95 || rows[1].Group != "m2" || rows[1].CacheWrite != 5 ||
		rows[2].Characters != 40 || rows[2].AudioTokens != 300 || rows[2].AudioSeconds != 4 {
		t.Errorf("bob by model %+v %v", rows, err)
	}
	q.By, q.Split, q.Member = reports.ByMember, reports.ByRoute, &alice
	rows, err = st.SummarizeUsage(ctx, q)
	if err != nil || len(rows) != 1 || rows[0].Split != "claude" || rows[0].Requests != 2 ||
		rows[0].TTFTP50 != 120 || rows[0].DurationP50 != 900 || rows[0].DurationP95 != 900 {
		t.Errorf("alice by route %+v %v", rows, err)
	}
	if _, err := st.SummarizeUsage(ctx, reports.UsageQuery{By: reports.ByDay, Split: reports.ByDay}); !errors.Is(err, reports.ErrBadGroup) {
		t.Errorf("split by the same dimension: %v", err)
	}
	q.Split = ""
	q.By, q.Member = reports.ByDay, nil
	pid := uuid.NewV7()
	q.Project = &pid
	if rows, err := st.SummarizeUsage(ctx, q); err != nil || len(rows) != 0 {
		t.Errorf("by project filter %+v %v", rows, err)
	}
	if _, err := st.SummarizeUsage(ctx, reports.UsageQuery{By: "nope"}); !errors.Is(err, reports.ErrBadGroup) {
		t.Errorf("bad group: %v", err)
	}
	recent, err := st.UsagePage(ctx, reports.UsageFilter{Member: &alice}, page.Query{})
	if err != nil || len(recent.Items) != 2 {
		t.Errorf("recent %d %v", len(recent.Items), err)
	}
	speech, err := st.UsagePage(ctx, reports.UsageFilter{Member: &bob}, page.Query{})
	found := false
	for _, u := range speech.Items {
		found = found || u.ClientDialect == "speech" && u.Characters == 40 && u.AudioOutputTokens == 300 && u.AudioSeconds == 4
	}
	if err != nil || !found {
		t.Errorf("speech records %+v %v", speech.Items, err)
	}
	if all, _ := st.UsagePage(ctx, reports.UsageFilter{}, page.Query{Limit: 2}); len(all.Items) != 2 || all.Next == "" {
		t.Errorf("limit: %+v", all)
	}
	n, err := st.EnsurePartitions(ctx, 4)
	if err != nil || n < 1 {
		t.Errorf("partitions %d %v", n, err)
	}
	if n, _ := st.EnsurePartitions(ctx, 4); n != 0 {
		t.Errorf("partitions again %d", n)
	}
}

func TestProxiesSealed(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	px := upstream.Proxy{Name: "tokyo", URL: "socks5h://10.0.0.1:1080", Username: "u", Password: "pw secret"}
	if err := st.CreateProxy(ctx, &px); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateProxy(ctx, &upstream.Proxy{Name: "TOKYO", URL: "http://x:1"}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("duplicate name: %v", err)
	}
	r, err := db.Get[struct {
		Password string `db:"password"`
	}](ctx, "SELECT password FROM proxies WHERE id=@id", cask.Args{"id": px.ID})
	if err != nil || r.Password == "pw secret" || r.Password[:6] != "wenc1:" {
		t.Errorf("stored password %q %v", r.Password, err)
	}
	p := upstream.Provider{Name: "oai", Preset: "openai", ProxyID: &px.ID}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	got, err := st.Provider(ctx, p.ID)
	if err != nil || got.UpstreamProxy() != "socks5h://u:pw%20secret@10.0.0.1:1080" {
		t.Errorf("provider proxy %q %v", got.UpstreamProxy(), err)
	}
	if users, _ := st.ProxyUsers(ctx, px.ID); len(users) != 1 || users[0] != "oai" {
		t.Errorf("users %v", users)
	}
	if err := st.DeleteProxy(ctx, px.ID); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("delete in use: %v", err)
	}
	if _, _, err := st.RecordProxyCheck(ctx, px.ID, upstream.ProxyCheck{OK: true, IP: "203.0.113.7"}); err != nil {
		t.Fatal(err)
	}
	if back, _ := st.Proxy(ctx, px.ID); back.Check == nil || back.Check.IP != "203.0.113.7" || back.Password != "pw secret" {
		t.Errorf("proxy %+v", back)
	}

	// Two failures in a row take it down, which its providers show; a
	// success brings it back.
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	if back, m, err := st.RecordProxyCheck(ctx, px.ID, upstream.ProxyCheck{At: t0, Error: "refused"}); err != nil || m.To != "" || back.State() != upstream.ProxyUp || back.Failures != 1 {
		t.Fatalf("first failure %+v %+v %v", back, m, err)
	}
	back, m, err := st.RecordProxyCheck(ctx, px.ID, upstream.ProxyCheck{At: t0.Add(time.Minute), Error: "refused"})
	if err != nil || m.To != upstream.ProxyDown || !m.Since.Equal(t0.Add(time.Minute)) {
		t.Fatalf("second failure %+v %v", m, err)
	}
	if back, _ := st.Proxy(ctx, px.ID); back.State() != upstream.ProxyDown || back.Failures != 2 || back.DownSince == nil ||
		!back.DownSince.Equal(t0.Add(time.Minute)) || back.Check.Error != "refused" {
		t.Errorf("down proxy %+v", back)
	}
	if got, _ := st.Provider(ctx, p.ID); !got.ProxyDown {
		t.Error("provider does not show its proxy down")
	}
	if list, _ := st.Providers(ctx); len(list) != 1 || !list[0].ProxyDown {
		t.Errorf("providers %+v", list)
	}
	if pg, _ := st.ProvidersPage(ctx, page.Query{}); len(pg.Items) != 1 || !pg.Items[0].ProxyDown {
		t.Errorf("providers page %+v", pg.Items)
	}
	if _, m, _ := st.RecordProxyCheck(ctx, px.ID, upstream.ProxyCheck{At: t0.Add(2 * time.Minute), Error: "refused"}); m.To != "" {
		t.Errorf("moved again while down: %+v", m)
	}
	// An admin's update keeps the state.
	back.Description = "edited"
	if err := st.UpdateProxy(ctx, &back); err != nil {
		t.Fatal(err)
	}
	if back, _ := st.Proxy(ctx, px.ID); back.DownSince == nil || back.Failures != 3 || back.Description != "edited" {
		t.Errorf("update lost the state %+v", back)
	}
	back, m, err = st.RecordProxyCheck(ctx, px.ID, upstream.ProxyCheck{At: t0.Add(3 * time.Minute), OK: true})
	if err != nil || m.To != upstream.ProxyUp || !m.Since.Equal(t0.Add(time.Minute)) || back.State() != upstream.ProxyUp {
		t.Fatalf("recovery %+v %+v %v", back, m, err)
	}
	if got, _ := st.Provider(ctx, p.ID); got.ProxyDown {
		t.Error("provider still shows its proxy down")
	}
	// A new address forgets the tests of the old one.
	st.RecordProxyCheck(ctx, px.ID, upstream.ProxyCheck{At: t0.Add(4 * time.Minute), Error: "refused"})
	back.URL = "socks5h://10.0.0.2:1080"
	if err := st.UpdateProxy(ctx, &back); err != nil {
		t.Fatal(err)
	}
	if back, _ := st.Proxy(ctx, px.ID); back.State() != upstream.ProxyUnknown || back.Failures != 0 || back.Check != nil {
		t.Errorf("new address kept the old state %+v", back)
	}
	if _, _, err := st.RecordProxyCheck(ctx, uuid.NewV7(), upstream.ProxyCheck{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown proxy: %v", err)
	}

	got.ProxyID = nil
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProxy(ctx, px.ID); err != nil {
		t.Fatal(err)
	}
}
