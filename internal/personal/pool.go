package personal

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// errUnsaved marks a change that the workspace did not save.
var errUnsaved = errors.New("cannot save pool")

// workers makes the worker of each profile and keeps it once mounted,
// also after it is unmounted, so that a remounted profile shares its
// semaphore with a stream still draining. The server's edit lock guards
// it.
type workers struct {
	home    string
	plugins Plugins
	byRef   map[string]*plugin
}

func newWorkers(home string, plugins Plugins) *workers {
	return &workers{home: home, plugins: plugins, byRef: map[string]*plugin{}}
}

// get returns the kept worker of provider id's profile, or a new one.
func (w *workers) get(id, profile string) *plugin {
	if p := w.byRef[id+":"+profile]; p != nil {
		return p
	}
	base := w.plugins[id]
	p := newPlugin(base.file, base.dialect)
	p.home, p.profile = w.home, profile
	return p
}

// keep retains p as the worker of provider id's profile.
func (w *workers) keep(id string, p *plugin) { w.byRef[id+":"+p.profile] = p }

// snapshot builds the gateway's configuration from the aliases and the
// workers mounted for each provider, and the transport that reaches them.
func snapshot(wire inference.Resolver, owner access.Member, models []string, mounted map[string][]*plugin) (*inference.State, transport, error) {
	active := transport{}
	modelIDs := map[string]int{}
	d := inference.Data{Accounts: map[string]string{}, Members: []access.Member{owner}}
	seen := map[string]bool{}
	routes := map[string]bool{}
	for _, spec := range models {
		alias, ref, ok := strings.Cut(spec, "=")
		id, model, found := strings.Cut(ref, "/")
		list, known := mounted[id]
		if !ok || !found || !known || model == "" || strings.HasPrefix(model, "-") || strings.ContainsAny(model, " \n\r\t\x00") {
			return nil, nil, fmt.Errorf("expected alias=provider/model with a loaded provider, got %q", spec)
		}
		if routes[strings.ToLower(alias)] {
			return nil, nil, fmt.Errorf("duplicate alias %q", alias)
		}
		routes[strings.ToLower(alias)] = true
		rt := routing.Route{ID: uuid.NewV7(), Name: alias, CreatedAt: time.Now(), Strategy: routing.StrategyQuota}

		if modelIDs[ref] == 0 {
			modelIDs[ref] = len(modelIDs) + 1
		}
		for _, p := range list {
			// Give each profile a distinct health, cooldown and quota record.
			name := fmt.Sprintf("%s.%s.%d", id, p.profile, modelIDs[ref])
			if active[name] == nil {
				prov := upstream.Provider{ID: p.providerID(model), Name: name, Endpoints: map[string]string{p.dialect: "https://" + name + ".invalid"}}
				if err := prov.Validate(); err != nil {
					return nil, nil, err
				}
				active[name] = p
				d.Accounts[name] = id + ":" + p.profile
				d.Providers = append(d.Providers, prov)
			}
			rt.Targets = append(rt.Targets, routing.Target{Provider: name, Model: model})
		}
		seen[id] = true
		// Validate the alias even when its last profile has been removed.
		// A route without real targets stays out of the published state.
		if len(list) == 0 {
			rt.Targets = []routing.Target{{Provider: id, Model: model}}
		}
		if err := rt.Validate(); err != nil {
			return nil, nil, err
		}
		if len(list) > 0 {
			d.Routes = append(d.Routes, rt)
		}
	}
	for id := range mounted {
		if !seen[id] && (id != "codex" && id != "claude" || len(mounted[id]) != 1 || mounted[id][0].profile != defaultProfile) {
			return nil, nil, fmt.Errorf("plugin %q has no route, add -model alias=%s/model", id, id)
		}
	}
	st := inference.Build(d, wire, func(string) (*http.Client, error) {
		return &http.Client{Transport: active, Timeout: 10 * time.Minute}, nil
	})
	if len(st.Problems) > 0 {
		return nil, nil, errors.New(strings.Join(st.Problems, ", "))
	}
	return st, active, nil
}

// change mounts or unmounts the profile ref. It serializes writers, but
// never holds a lock needed by model requests while probing a new account
// or saving the pool.
func (s *Server) change(ctx context.Context, ref string, add bool) error {
	s.edit.Lock()
	defer s.edit.Unlock()
	id, name, err := splitProfile(ref)
	if err != nil {
		return err
	}
	current, ok := s.pool.mounted[id]
	if !ok {
		return errors.New("provider is not configured on this gateway")
	}
	ref = id + ":" + name
	i := slices.IndexFunc(current, func(p *plugin) bool { return p.profile == name })
	if (add && i >= 0) || (!add && !slices.Contains(s.pool.state.Members[id], name)) {
		return nil
	}
	next := maps.Clone(s.pool.mounted)
	var added *plugin
	var report allowance
	var readErr error
	if add {
		added = s.workers.get(id, name)
		if err := added.checkLogin(ctx); err != nil {
			return err
		}
		if s.pollOnAdd {
			report, readErr = added.read(ctx)
		}
		next[id] = append(slices.Clone(current), added)
	} else if i >= 0 {
		next[id] = slices.Delete(slices.Clone(current), i, i+1)
	}
	st, active, err := snapshot(s.wire, s.pool.state.Owner, s.pool.state.Models, next)
	if err != nil {
		return err
	}
	state, err := s.commands.Change(ctx, s.pool.state, id, name, add)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnsaved, err)
	}
	if report.ReadAt != nil {
		report.Account = ref
		s.readings.save(ctx, report)
	}
	if added != nil {
		s.workers.keep(id, added)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	retained := map[*plugin]*subscription{}
	for _, sub := range s.pool.accounts {
		retained[sub.worker] = sub
	}
	subs := subscriptions(st, active)
	var fresh []*subscription
	for i, sub := range subs {
		if old := retained[sub.worker]; old != nil {
			subs[i] = old
		} else {
			fresh = append(fresh, sub)
		}
	}
	s.publish(published{state: state, mounted: next, accounts: subs}, st)
	for _, sub := range fresh {
		// Without a fresh reading, a remounted account starts from its
		// last one.
		if cached, ok := s.readings.cached(ref); ok && report.ReadAt == nil {
			sub.report, report = cached, cached
		}
		s.applyReport(sub, report, readErr)
	}
	return nil
}

// setModels replaces the aliases. A provider that gains its first alias
// starts with an empty pool.
func (s *Server) setModels(ctx context.Context, models []string) error {
	s.edit.Lock()
	defer s.edit.Unlock()
	next := map[string][]*plugin{}
	for _, spec := range models {
		_, ref, _ := strings.Cut(spec, "=")
		id, _, _ := strings.Cut(ref, "/")
		if s.workers.plugins[id] == nil {
			return domain.Invalid("models", "provider is not loaded")
		}
		next[id] = s.pool.mounted[id]
	}
	if len(next) == 0 {
		return domain.Invalid("models", "at least one alias is required")
	}
	st, active, err := snapshot(s.wire, s.pool.state.Owner, models, next)
	if err != nil {
		return domain.Invalid("models", err.Error())
	}
	state, err := s.commands.SetModels(ctx, s.pool.state, models)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	reports := map[*plugin]allowance{}
	for _, old := range s.pool.accounts {
		reports[old.worker] = old.report
	}
	subs := subscriptions(st, active)
	s.publish(published{state: state, mounted: next, accounts: subs}, st)
	for _, sub := range subs {
		if report, ok := reports[sub.worker]; ok {
			s.applyReport(sub, report, nil)
		}
	}
	return nil
}

// publish serves next, under mu. The router keeps the quotas of the
// targets that stay, and takes those of new targets only once they are
// published, so the callers apply reports after it.
func (s *Server) publish(next published, st *inference.State) {
	s.pool = next
	s.gw.Apply(st)
}
