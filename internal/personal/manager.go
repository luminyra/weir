package personal

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/weir"

	"github.com/luminyra/seal"
	store "github.com/luminyra/weir/internal/adapter/persistence"
	poolapp "github.com/luminyra/weir/internal/application/pools"
	"github.com/luminyra/weir/internal/port/admin"
	"github.com/luminyra/weir/internal/port/gateway"
)

// The model API key is handed to agents. Only the local operator should
// be able to change which accounts receive their prompts.
const controlPath = "/personal/accounts"

type manager struct {
	api http.Handler
	*server
	edit    sync.Mutex
	home    string
	models  []string
	plugins map[string]*plugin
	mounted map[string][]*plugin
	// Retain each worker's semaphore across remove/add while a stream drains.
	workers          map[string]*plugin
	state            poolapp.State
	commands         poolapp.Commands
	executor         *store.Executor
	tokenFile, token string
	pollOnAdd        bool
}

func controlFile(home string, port int) string {
	return filepath.Join(home, ".weir", fmt.Sprintf("control-%d.key", port))
}

// Replace the control token atomically in its private directory.
func replacePrivate(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".weir-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func openManager(ctx context.Context, b startup, home string, port int, key seal.APIKey, models []string, plugins map[string]*plugin, poll bool) (*manager, error) {
	k := access.Key{ID: key.ID, Hash: key.Hash, Name: "personal"}
	plan, mounted, err := b.prepare(ctx, home, k, models, plugins)
	if err != nil || b.preview != nil {
		return nil, err
	}
	m := &manager{home: home, models: plan.Models, plugins: plugins, pollOnAdd: poll, workers: map[string]*plugin{}, tokenFile: controlFile(home, port), token: rand.Text(), mounted: mounted, state: plan, commands: poolapp.Commands{Store: b.st}}
	for id, list := range mounted {
		for _, p := range list {
			m.workers[id+":"+p.profile] = p
		}
	}
	st, active, err := snapshot(plan.Owner, plan.Models, mounted)
	if err != nil {
		return nil, err
	}
	gw, err := gateway.New(st, gateway.Options{Keys: b.st, Recorder: b.recorder, MaxAttempts: math.MaxInt, Version: "personal"})
	if err != nil {
		return nil, err
	}
	m.server = &server{Gateway: gw, member: plan.Owner, accounts: subscriptions(st, active), quotas: b.st}
	m.server.bootstrapID = key.ID
	services := weir.NewServices(weir.Deps{Store: b.st, TrustedWard: b.trustedWard}).Bind(gw, nil)
	m.api = admin.New(admin.Options{Services: services.Admin(), Auth: gw, Private: &admin.PrivateControl{Authorize: m.authorized, Owner: plan.Owner, BootstrapKey: key.ID}})
	readings, err := b.st.LastReadings(ctx, plan.Owner)
	if err != nil {
		return nil, err
	}
	for _, a := range readings {
		m.reports.Store(a.Account, allowance(a))
		for _, sub := range m.accounts {
			if sub.report.Account == a.Account {
				m.applyReport(sub, allowance(a), nil)
			}
		}
	}
	if err := replacePrivate(m.tokenFile, []byte(m.token)); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *manager) close() {
	if b, err := os.ReadFile(m.tokenFile); err == nil && string(b) == m.token {
		_ = os.Remove(m.tokenFile)
	}
}

func (m *manager) names() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeNames()
}
func (m *manager) activeNames() []string {
	names := make([]string, 0, len(m.accounts))
	for _, s := range m.accounts {
		names = append(names, s.report.Account)
	}
	return names
}

func (p *plugin) checkLogin(ctx context.Context) error {
	if err := p.checkProfile(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := worker(ctx, "check", p.file, "")
	cmd.Env = p.env()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("no active subscription login, run weir auth login %s:%s", p.file, p.profile)
	}
	return nil
}

// change serializes writers, but never holds a lock needed by model
// requests while probing a new account or writing its profile name.
func (m *manager) change(ctx context.Context, ref string, add bool) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	id, name, err := splitProfile(ref)
	if err != nil {
		return err
	}
	pool, ok := m.mounted[id]
	if !ok {
		return errors.New("provider is not configured on this gateway")
	}
	ref = id + ":" + name
	i := slices.IndexFunc(pool, func(p *plugin) bool { return p.profile == name })
	if (add && i >= 0) || (!add && !slices.Contains(m.state.Members[id], name)) {
		return nil
	}
	next := maps.Clone(m.mounted)
	var added *plugin
	var report allowance
	var readErr error
	if add {
		added = m.workers[ref]
		if added == nil {
			base := m.plugins[id]
			added = newPlugin(base.file, base.dialect)
			added.home, added.profile = m.home, name
		}
		if err := added.checkLogin(ctx); err != nil {
			return err
		}
		if m.pollOnAdd {
			report, readErr = added.read(ctx)
		}
		next[id] = append(slices.Clone(pool), added)
	} else if i >= 0 {
		next[id] = slices.Delete(slices.Clone(pool), i, i+1)
	}
	st, active, err := snapshot(m.member, m.models, next)
	if err != nil {
		return err
	}
	subs := subscriptions(st, active)
	state, err := m.commands.Change(ctx, m.state, id, name, add)
	if err != nil {
		return fmt.Errorf("cannot save pool: %w", err)
	}
	if added != nil && report.ReadAt != nil {
		report.Account = ref
		m.saveReading(ctx, report)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	retained := map[*plugin]*subscription{}
	for _, sub := range m.accounts {
		retained[sub.worker] = sub
	}
	for i, sub := range subs {
		if old := retained[sub.worker]; old != nil {
			subs[i] = old
			continue
		}
		if cached, ok := m.reports.Load(ref); ok && report.ReadAt == nil {
			sub.report = cached.(allowance)
			report = sub.report
		}
		m.applyReport(sub, report, readErr)
	}
	if added != nil {
		m.workers[ref] = added
	}
	m.mounted, m.state, m.accounts = next, state, subs
	m.Apply(st)
	return nil
}

func (m *manager) authorized(r *http.Request) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+m.token)) == 1
}

func (m *manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if m.executor != nil && !m.executor.Active(r.Context()) {
		http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	if strings.HasPrefix(r.URL.Path, admin.Prefix) {
		m.api.ServeHTTP(w, r)
		return
	}
	if r.URL.Path != modelsPath && r.URL.Path != controlPath && !strings.HasPrefix(r.URL.Path, controlPath+"/") {
		m.server.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !m.authorized(r) {
		http.Error(w, "invalid control key", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == modelsPath {
		m.modelControl(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.URL.Path != controlPath {
			http.NotFound(w, r)
			return
		}
	case http.MethodPut, http.MethodDelete:
		ref, ok := strings.CutPrefix(r.URL.Path, controlPath+"/")
		if !ok || strings.Contains(ref, "/") || !strings.Contains(ref, ":") {
			http.Error(w, "expected provider:profile", http.StatusBadRequest)
			return
		}
		if err := m.change(r.Context(), ref, r.Method == http.MethodPut); err != nil {
			if errors.Is(err, domain.ErrConflict) {
				http.Error(w, "pool revision changed", http.StatusConflict)
				return
			}
			if strings.HasPrefix(err.Error(), "cannot save pool:") {
				http.Error(w, "cannot save pool", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	m.mu.RLock()
	w.Header().Set("X-Weir-Revision", fmt.Sprint(m.state.Revision))
	names := m.activeNames()
	m.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, names)
}
