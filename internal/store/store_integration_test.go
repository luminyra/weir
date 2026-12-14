//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal"
	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/core"
	"github.com/luminyra/weir/internal/secret"
	"github.com/luminyra/weir/internal/store"
	"github.com/luminyra/weir/internal/store/dbtest"
)

func TestMembersProjectsKeys(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	m := core.Member{Name: "Alice", Email: "a@example.com", Role: core.RoleAdmin}
	if err := st.CreateMember(ctx, &m); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateMember(ctx, &core.Member{Name: "alice", Role: core.RoleMember}); !errors.Is(err, core.ErrConflict) {
		t.Errorf("duplicate name: %v", err)
	}
	if err := st.CreateMember(ctx, &core.Member{Name: "", Role: core.RoleMember}); !errors.Is(err, core.ErrInvalid) {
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

	p := core.Project{Name: "web"}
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
	k := core.Key{ID: rec.ID, Hash: rec.Hash, Name: "laptop", MemberID: m.ID, ProjectID: &p.ID, Allowed: []string{"claude-*"}, RPM: 60}
	if err := st.CreateKey(ctx, &k); err != nil {
		t.Fatal(err)
	}
	bad := core.Key{ID: "x", MemberID: uuid.NewV7()}
	if err := st.CreateKey(ctx, &bad); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("key of no member: %v", err)
	}
	got2, err := st.Key(ctx, k.ID)
	if err != nil || got2.Hash != rec.Hash || got2.Allowed[0] != "claude-*" || *got2.ProjectID != p.ID {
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
	keys, err := st.KeysPage(ctx, &m.ID, store.PageQuery{})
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
	if _, err := st.Key(ctx, k.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("key after member delete: %v", err)
	}
	if err := st.DeleteMember(ctx, m.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestProvidersSealed(t *testing.T) {
	ctx := t.Context()
	db, st := dbtest.Store(t)
	p := core.Provider{Name: "anthropic-main", Preset: "anthropic", Credential: "sk-ant-secret", Headers: map[string]string{"X-Team": "a"}}
	if err := st.CreateProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	type raw struct {
		Credential string `db:"credential"`
	}
	r, err := db.Get[raw](ctx, "SELECT credential FROM providers WHERE id = @id", cask.Args{"id": p.ID})
	if err != nil || r.Credential == "sk-ant-secret" || len(r.Credential) < 10 || r.Credential[:6] != "wenc1:" {
		t.Errorf("stored credential %q %v", r.Credential, err)
	}
	got, err := st.Provider(ctx, p.ID)
	if err != nil || got.Credential != "sk-ant-secret" || got.Headers["X-Team"] != "a" {
		t.Errorf("provider %+v %v", got, err)
	}
	changed, err := st.DisableProvider(ctx, p.ID, "401")
	if err != nil || !changed {
		t.Errorf("disable %v %v", changed, err)
	}
	if changed, _ := st.DisableProvider(ctx, p.ID, "again"); changed {
		t.Error("disabled twice")
	}
	got, _ = st.Provider(ctx, p.ID)
	if !got.Disabled || got.DisabledReason != "401" || got.DisabledBy != core.DisabledAuto {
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
	got.Disabled, got.DisabledBy, got.NoProbe = true, core.DisabledAdmin, true
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if changed, _ := st.EnableProvider(ctx, p.ID); changed {
		t.Error("enabled a provider an admin turned off")
	}
	got, _ = st.Provider(ctx, p.ID)
	if !got.NoProbe || got.DisabledBy != core.DisabledAdmin {
		t.Errorf("admin-disabled provider %+v", got)
	}
	got.Disabled, got.DisabledReason, got.Credential = false, "", "sk-new"
	got.Options = map[string]string{"region": "us-east-1"}
	if err := st.UpdateProvider(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Provider(ctx, p.ID); got.Options["region"] != "us-east-1" {
		t.Errorf("options %v", got.Options)
	}

	// Rotation: a store with a new primary key opens the old value and
	// seals it again.
	old := make([]byte, 32)
	next := make([]byte, 32)
	next[0] = 1
	ring, _ := secret.NewKeyring("2", map[string][]byte{"1": old, "2": next})
	st2 := store.New(db, ring)
	n, err := st2.ResealCredentials(ctx)
	if err != nil || n != 1 {
		t.Fatalf("reseal %d %v", n, err)
	}
	if n, _ := st2.ResealCredentials(ctx); n != 0 {
		t.Errorf("resealed again: %d", n)
	}
	list, err := st2.Providers(ctx)
	if err != nil || len(list) != 1 || list[0].Credential != "sk-new" {
		t.Errorf("after rotation %+v %v", list, err)
	}
	// The old keyring alone cannot open it.
	if _, err := st.Providers(ctx); err == nil {
		t.Error("old keyring opened a value sealed with the new key")
	}
	if err := st2.DeleteProvider(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st2.Provider(ctx, p.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("deleted provider: %v", err)
	}
}

func TestRoutesModelsBudgetsAudit(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	r := core.Route{Name: "claude", Strategy: core.StrategyPriority, Sticky: true,
		Targets: []core.Target{{Provider: "a", Model: "m", Priority: 1}, {Provider: "b", Model: "m"}}}
	if err := st.CreateRoute(ctx, &r); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRoute(ctx, &core.Route{Name: "CLAUDE", Strategy: core.StrategyPriority, Targets: r.Targets}); !errors.Is(err, core.ErrConflict) {
		t.Errorf("duplicate route: %v", err)
	}
	r.Targets = r.Targets[:1]
	if err := st.UpdateRoute(ctx, &r); err != nil {
		t.Fatal(err)
	}
	got, err := st.Route(ctx, r.ID)
	if err != nil || len(got.Targets) != 1 || !got.Sticky {
		t.Errorf("route %+v %v", got, err)
	}
	if err := st.DeleteRoute(ctx, r.ID); err != nil {
		t.Fatal(err)
	}

	price := &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: toll.DollarPerMillion}}
	if err := st.PutModel(ctx, &core.Model{Name: "m", Price: price, ContextWindow: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutModel(ctx, &core.Model{Name: "m", ContextWindow: 2000}); err != nil {
		t.Fatal(err)
	}
	models, err := st.Models(ctx)
	if err != nil || len(models) != 1 || models[0].ContextWindow != 2000 || models[0].Price != nil {
		t.Errorf("models %+v %v", models, err)
	}
	if err := st.DeleteModel(ctx, "m"); err != nil {
		t.Fatal(err)
	}

	b := core.Budget{Subject: "member:x", Limits: []core.Limit{{Window: "month", Max: 100 * toll.Dollar}, {Window: "5h", Max: 5 * toll.Dollar}}}
	if err := st.PutBudget(ctx, &b); err != nil {
		t.Fatal(err)
	}
	gb, err := st.Budget(ctx, "member:x")
	if err != nil || len(gb.Limits) != 2 || gb.Limits[1].Window != "5h" || gb.Limits[0].Max != 100*toll.Dollar {
		t.Errorf("budget %+v %v", gb, err)
	}
	if err := st.PutBudget(ctx, &core.Budget{Subject: "nobody", Limits: b.Limits}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("bad subject: %v", err)
	}
	if err := st.DeleteBudget(ctx, "member:x"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Budget(ctx, "member:x"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("deleted budget: %v", err)
	}

	if err := st.Audit(ctx, store.AuditEntry{ActorKeyID: "k", Action: "create", Resource: "member", ResourceID: "1", Detail: map[string]any{"name": "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Audit(ctx, store.AuditEntry{Action: "delete", Resource: "member"}); err != nil {
		t.Fatal(err)
	}
	log, err := st.AuditPage(ctx, store.PageQuery{Limit: 1})
	if err != nil || len(log.Items) != 1 || log.Items[0].Action != "delete" || log.Next == "" {
		t.Errorf("audit %+v %v", log, err)
	}
	log, err = st.AuditPage(ctx, store.PageQuery{Limit: 1, After: log.Next})
	if err != nil || len(log.Items) != 1 || log.Items[0].Detail["name"] != "a" || log.Next != "" {
		t.Errorf("audit page 2 %+v %v", log, err)
	}
	if _, err := st.AuditPage(ctx, store.PageQuery{After: "bogus"}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("bad cursor: %v", err)
	}
	if _, err := st.AuditPage(ctx, store.PageQuery{Limit: 1000}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("huge limit: %v", err)
	}
	if err := st.Notify(ctx); err != nil {
		t.Error(err)
	}
}

func TestUsage(t *testing.T) {
	ctx := t.Context()
	_, st := dbtest.Store(t)
	alice, bob := uuid.NewV7(), uuid.NewV7()
	now := time.Now().UTC()
	recs := []store.Usage{
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &alice, KeyID: "k1", Route: "claude", Provider: "a", UpstreamModel: "m1", Status: 200, InputTokens: 10, OutputTokens: 5, Cost: 300},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &alice, KeyID: "k1", Route: "claude", Provider: "a", UpstreamModel: "m1", Status: 429, ErrorKind: "rate_limit"},
		{ID: uuid.NewV7(), CreatedAt: now, MemberID: &bob, KeyID: "k2", Route: "gpt", Provider: "b", UpstreamModel: "m2", Status: 200, InputTokens: 1, OutputTokens: 1, Cost: 100, CacheWrite5m: 2, CacheWrite1h: 3},
		// Far in the past, in the default partition.
		{ID: uuid.NewV7(), CreatedAt: now.AddDate(-3, 0, 0), MemberID: &bob, KeyID: "k2", Status: 200, Cost: 1000},
	}
	if err := st.InsertUsage(ctx, recs); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertUsage(ctx, nil); err != nil {
		t.Error(err)
	}
	q := store.UsageQuery{From: now.Add(-time.Hour), To: now.Add(time.Hour), By: store.ByMember}
	rows, err := st.SummarizeUsage(ctx, q)
	if err != nil || len(rows) != 2 || rows[0].Group != alice.String() || rows[0].Requests != 2 || rows[0].Errors != 1 || rows[0].Cost != 300 {
		t.Errorf("by member %+v %v", rows, err)
	}
	q.By, q.Member = store.ByModel, &bob
	rows, err = st.SummarizeUsage(ctx, q)
	if err != nil || len(rows) != 1 || rows[0].Group != "m2" || rows[0].CacheWrite != 5 {
		t.Errorf("bob by model %+v %v", rows, err)
	}
	q.By, q.Member = store.ByDay, nil
	pid := uuid.NewV7()
	q.Project = &pid
	if rows, err := st.SummarizeUsage(ctx, q); err != nil || len(rows) != 0 {
		t.Errorf("by project filter %+v %v", rows, err)
	}
	if _, err := st.SummarizeUsage(ctx, store.UsageQuery{By: "nope"}); !errors.Is(err, store.ErrBadGroup) {
		t.Errorf("bad group: %v", err)
	}
	recent, err := st.UsagePage(ctx, &alice, store.PageQuery{})
	if err != nil || len(recent.Items) != 2 {
		t.Errorf("recent %d %v", len(recent.Items), err)
	}
	if all, _ := st.UsagePage(ctx, nil, store.PageQuery{Limit: 2}); len(all.Items) != 2 || all.Next == "" {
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
