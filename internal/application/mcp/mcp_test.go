package mcp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/app"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// fakeClient lists what list returns after wait.
type fakeClient struct {
	mu    sync.Mutex
	reads int
	wait  time.Duration
	tools []mcp.Tool
	err   error
	kept  func(uuid.UUID) bool
}

func (f *fakeClient) Tools(ctx context.Context, _ mcp.Server) (mcp.Listing, error) {
	f.mu.Lock()
	f.reads++
	wait, tools, err := f.wait, f.tools, f.err
	f.mu.Unlock()
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return mcp.Listing{}, ctx.Err()
	}
	return mcp.Listing{Tools: tools, Skipped: []mcp.Skipped{{Name: "odd name", Reason: "the name"}}, Version: "v"}, err
}

func (f *fakeClient) Call(context.Context, mcp.Server, string, mcp.Tool, jsontext.Value, func(done, total float64)) (mcp.Result, error) {
	return mcp.Result{}, nil
}
func (f *fakeClient) Forget(keep func(uuid.UUID) bool) { f.kept = keep }

func (f *fakeClient) set(wait time.Duration, err error, names ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wait, f.err, f.tools = wait, err, nil
	for _, n := range names {
		f.tools = append(f.tools, mcp.Tool{Name: n})
	}
}

func (f *fakeClient) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

func names(c *Catalog) string {
	_, offers := c.Offers()
	var out []string
	for _, o := range offers {
		out = append(out, o.Name)
	}
	return strings.Join(out, " ")
}

func TestCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{}
		client.set(time.Second, nil, "b", "a")
		c := NewCatalog(CatalogConfig{Client: client, TTL: time.Minute, Timeout: 10 * time.Second, Logger: slog.New(slog.DiscardHandler)})
		server := mcp.Server{ID: uuid.NewV7(), Name: "s", Enabled: true, UpdatedAt: time.Now()}
		me, other := uuid.NewV7(), uuid.NewV7()
		grants := []mcp.Grant{{Server: server.ID, Application: me, Tools: []string{"a"}}}
		c.Apply([]mcp.Server{server}, grants)
		if client.kept(uuid.NewV7()) || !client.kept(server.ID) {
			t.Error("the client is told to keep the wrong servers")
		}
		c.Ensure(t.Context(), other)
		if client.count() != 0 {
			t.Fatal("a server read for an application without a grant")
		}

		// Many callers at once cause one read, and all wait for it.
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				c.Ensure(t.Context(), me)
				if got := names(c); got != "s__a s__b" {
					t.Errorf("offers %q", got)
				}
			})
		}
		wg.Wait()
		if client.count() != 1 {
			t.Errorf("%d reads", client.count())
		}
		if _, ok := c.Allowed(me, server.ID, "a"); !ok {
			t.Error("a granted tool is refused")
		}
		for _, no := range []struct {
			app  uuid.UUID
			tool string
		}{{me, "b"}, {other, "a"}} {
			if _, ok := c.Allowed(no.app, server.ID, no.tool); ok {
				t.Errorf("%v allowed", no)
			}
		}
		if c.ServerOf("s__a") != "s" || c.ServerOf("x__a") != "" || c.ServerOf("s") != "" {
			t.Error("ServerOf")
		}

		// Old tools are read again in the background and kept while the
		// server fails, which is not asked again at once.
		version := c.Version()
		client.set(time.Second, errors.New("down"))
		time.Sleep(2 * time.Minute)
		began := time.Now()
		c.Ensure(t.Context(), me)
		if time.Since(began) != 0 {
			t.Error("waited for a refresh")
		}
		time.Sleep(2 * time.Second)
		c.Ensure(t.Context(), me)
		st, ok := c.Status(server)
		if client.count() != 2 || !ok || st.Err != "down" || names(c) != "s__a s__b" || c.Version() != version {
			t.Errorf("%d reads, status %+v, %q", client.count(), st, names(c))
		}
		client.set(0, nil, "c")
		time.Sleep(listRetry)
		c.Ensure(t.Context(), me)
		synctest.Wait()
		if st, _ = c.Status(server); names(c) != "s__c" || st.Err != "" || c.Version() == version {
			t.Errorf("%q, status %+v", names(c), st)
		}

		// A server configured anew is read anew; one that hangs is given
		// up, and holds a caller up only once.
		client.set(time.Hour, nil)
		server.UpdatedAt = time.Now()
		c.Apply([]mcp.Server{server}, grants)
		if _, ok := c.Status(server); ok || names(c) != "" {
			t.Error("tools of the old configuration are offered")
		}
		began = time.Now()
		c.Ensure(t.Context(), me)
		if d := time.Since(began); d != 10*time.Second {
			t.Errorf("waited %s", d)
		}
		time.Sleep(listRetry)
		began = time.Now()
		c.Ensure(t.Context(), me)
		if d := time.Since(began); d != 0 {
			t.Errorf("waited %s again", d)
		}
		if st, _ = c.Status(server); !strings.Contains(st.Err, "in time") {
			t.Errorf("status %+v", st)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		c.Refresh(ctx, server) // joins the read under way, as long as ctx lasts
		time.Sleep(time.Minute)

		// Deleted and turned off.
		client.set(0, nil, "a")
		if st := c.Refresh(t.Context(), server); len(st.Tools) != 1 || len(st.Skipped) != 1 {
			t.Errorf("refresh %+v", st)
		}
		server.Enabled = false
		c.Apply([]mcp.Server{server}, grants)
		if _, ok := c.Allowed(me, server.ID, "a"); ok || names(c) != "" {
			t.Error("a server turned off is offered")
		}
		c.Apply(nil, nil)
		if _, ok := c.Status(server); ok || c.ServerOf("s__a") != "" {
			t.Error("a deleted server is known")
		}
	})
}

// world keeps servers, grants and the audit log in memory.
type world struct {
	servers map[uuid.UUID]mcp.Server
	grants  []mcp.Grant
	app     app.Application
	filter  CallFilter
	audit   []audit.Entry
}

func (w *world) MCPServer(_ context.Context, id uuid.UUID) (mcp.Server, error) {
	if s, ok := w.servers[id]; ok {
		return s, nil
	}
	return mcp.Server{}, domain.ErrNotFound
}

func (w *world) MCPServerByName(_ context.Context, name string) (mcp.Server, error) {
	for _, s := range w.servers {
		if s.Name == name {
			return s, nil
		}
	}
	return mcp.Server{}, domain.ErrNotFound
}

func (w *world) MCPServersPage(context.Context, page.Query) (page.Page[mcp.Server], error) {
	return page.Page[mcp.Server]{}, nil
}

func (w *world) CreateMCPServer(_ context.Context, s *mcp.Server) error {
	s.ID = uuid.NewV7()
	w.servers[s.ID] = *s
	return nil
}

func (w *world) UpdateMCPServer(_ context.Context, s *mcp.Server) error {
	w.servers[s.ID] = *s
	return nil
}

func (w *world) DeleteMCPServer(_ context.Context, id uuid.UUID) error {
	delete(w.servers, id)
	return nil
}

func (w *world) MCPServerGrants(context.Context, uuid.UUID) ([]mcp.Grant, error) {
	return w.grants, nil
}

func (w *world) PutMCPGrant(_ context.Context, g *mcp.Grant) error {
	w.grants = []mcp.Grant{*g}
	return nil
}

func (w *world) DeleteMCPGrant(context.Context, uuid.UUID, uuid.UUID) error {
	if len(w.grants) == 0 {
		return domain.ErrNotFound
	}
	w.grants = nil
	return nil
}

func (w *world) MCPCallsPage(_ context.Context, f CallFilter, _ page.Query) (page.Page[mcp.Call], error) {
	w.filter = f
	return page.Page[mcp.Call]{}, nil
}

func (w *world) Application(_ context.Context, ref string) (app.Application, error) {
	if ref != w.app.Name {
		return app.Application{}, domain.ErrNotFound
	}
	return w.app, nil
}

func (w *world) Member(_ context.Context, ref string) (access.Member, error) {
	if ref != "alice" {
		return access.Member{}, domain.ErrNotFound
	}
	return access.Member{ID: uuid.NewV7(), Name: ref}, nil
}

func (w *world) Audit(_ context.Context, e audit.Entry) error {
	w.audit = append(w.audit, e)
	return nil
}
func (w *world) Notify(context.Context) error                                 { return nil }
func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

type patch string

func (p patch) Fields() (map[string]bool, error) {
	var m map[string]any
	err := json.Unmarshal([]byte(p), &m)
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out, err
}
func (p patch) Apply(v any) error { return json.Unmarshal([]byte(p), v) }

func TestServers(t *testing.T) {
	ctx := t.Context()
	w := &world{servers: map[uuid.UUID]mcp.Server{}, app: app.Application{ID: uuid.NewV7(), Name: "editor"}}
	client := &fakeClient{}
	client.set(0, nil, "search")
	s := &Servers{Repo: w, Directory: w, Changes: &changes.Service{Store: w}}
	actor := access.Actor{Member: uuid.NewV7(), Admin: true}

	in := mcp.Server{Name: "docs", URL: "https://docs.example.com/mcp", Token: "hidden-token", Headers: map[string]string{"X-Key": "hidden-value"}}
	srv, err := s.Create(ctx, actor, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, access.Actor{Member: uuid.NewV7()}, in); err == nil {
		t.Error("a member who is no admin created a server")
	}
	plain := in
	plain.URL = "http://docs.internal/mcp"
	if _, err := s.Create(ctx, actor, plain); err == nil || !strings.Contains(err.Error(), "allow_private_networks") {
		t.Errorf("plain HTTP: %v", err)
	}
	s.AllowPrivateNetworks = true
	if _, err := s.Create(ctx, actor, plain); err != nil {
		t.Errorf("plain HTTP on private networks: %v", err)
	}
	s.AllowPrivateNetworks = false

	// The secrets do not follow the URL to another host.
	if _, err := s.Update(ctx, actor, srv.ID.String(), patch(`{"url":"https://evil.example.com/mcp"}`)); err == nil {
		t.Error("the credentials went to another host")
	}
	if _, err := s.Update(ctx, actor, srv.ID.String(), patch(`{"url":"https://evil.example.com/mcp","token":"new"}`)); err == nil {
		t.Error("the headers went to another host")
	}
	if got, err := s.Update(ctx, actor, srv.ID.String(), patch(`{"url":"https://docs.example.com/v2","rpm":5}`)); err != nil || got.Token != "hidden-token" || got.RPM != 5 || len(got.Headers) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := s.Update(ctx, actor, srv.ID.String(), patch(`{"url":"https://new.example.com/","token":"","headers":{"X-Other":"v"}}`)); err != nil || got.Token != "" || len(got.Headers) != 1 || got.Headers["X-Other"] != "v" {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := s.Update(ctx, actor, srv.ID.String(), patch(`{"name":"Not Valid"}`)); err == nil {
		t.Error("a bad name accepted")
	}

	id := srv.ID.String()
	for _, bad := range [][]string{nil, {"*", "a"}, {"a", "a"}, {"a b"}} {
		if _, err := s.Grant(ctx, actor, id, "editor", bad); err == nil {
			t.Errorf("tools %q granted", bad)
		}
	}
	if _, err := s.Grant(ctx, actor, id, "nobody", []string{"*"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown application: %v", err)
	}
	if g, err := s.Grant(ctx, actor, id, "editor", []string{"search"}); err != nil || g.Application != w.app.ID {
		t.Errorf("%+v %v", g, err)
	}
	if list, err := s.Grants(ctx, id); err != nil || len(list) != 1 {
		t.Errorf("%v %v", list, err)
	}
	if err := errors.Join(s.Revoke(ctx, actor, id, "editor")); err != nil {
		t.Error(err)
	}
	if err := s.Revoke(ctx, actor, id, "editor"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("revoked twice: %v", err)
	}

	if _, err := s.Calls(ctx, CallRequest{Application: "editor", Member: "alice", Server: "docs", Outcome: "ok"}, page.Query{}); err != nil || *w.filter.Application != w.app.ID || w.filter.Member == nil || w.filter.Server != "docs" {
		t.Errorf("%+v %v", w.filter, err)
	}
	for _, r := range []CallRequest{{Application: "x"}, {Member: "x"}} {
		if _, err := s.Calls(ctx, r, page.Query{}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%+v: %v", r, err)
		}
	}

	// Without the gateway no server is called.
	if _, st, err := s.Tools(ctx, id, false); err != nil || !st.ReadAt.IsZero() {
		t.Errorf("%+v %v", st, err)
	}
	if _, _, err := s.Tools(ctx, id, true); err == nil || client.count() != 0 {
		t.Errorf("refreshed with the gateway off: %v", err)
	}
	s.Catalog = NewCatalog(CatalogConfig{Client: client})
	if _, st, err := s.Tools(ctx, id, true); err != nil || len(st.Tools) != 1 {
		t.Errorf("%+v %v", st, err)
	}
	if _, st, err := s.Tools(ctx, id, false); err != nil || len(st.Tools) != 1 || client.count() != 1 {
		t.Errorf("%+v %v", st, err)
	}
	if err := s.Delete(ctx, actor, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, actor, id); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
	if text := fmt.Sprintf("%+v", w.audit); strings.Contains(text, "hidden") || !strings.Contains(text, "X-Key") || len(w.audit) != 7 {
		t.Errorf("%d audit entries: %s", len(w.audit), text)
	}
}
