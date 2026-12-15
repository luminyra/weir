package personal

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/luminyra/weir/internal/domain"
)

const modelsPath = "/personal/models"

func (m *manager) setModels(ctx context.Context, models []string) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	next := map[string][]*plugin{}
	for _, spec := range models {
		_, ref, _ := strings.Cut(spec, "=")
		id, _, _ := strings.Cut(ref, "/")
		if m.plugins[id] == nil {
			return domain.Invalid("models", "provider is not loaded")
		}
		next[id] = m.mounted[id]
	}
	if len(next) == 0 {
		return domain.Invalid("models", "at least one alias is required")
	}
	st, active, err := snapshot(m.member, models, next)
	if err != nil {
		return domain.Invalid("models", err.Error())
	}
	subs := subscriptions(st, active)
	state, err := m.commands.SetModels(ctx, m.state, models)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, sub := range subs {
		for _, old := range m.accounts {
			if old.worker == sub.worker {
				m.applyReport(sub, old.report, nil)
				break
			}
		}
	}
	m.state, m.models, m.mounted, m.accounts = state, state.Models, next, subs
	m.Apply(st)
	return nil
}

func (m *manager) modelControl(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var models []string
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &models); err != nil {
			http.Error(w, "expected a JSON list of alias=provider/model strings", http.StatusBadRequest)
			return
		}
		if err := m.setModels(r.Context(), models); err != nil {
			switch {
			case errors.Is(err, domain.ErrInvalid):
				http.Error(w, err.Error(), http.StatusBadRequest)
			case errors.Is(err, domain.ErrConflict):
				http.Error(w, "pool revision changed", http.StatusConflict)
			default:
				http.Error(w, "cannot update models", http.StatusServiceUnavailable)
			}
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	m.mu.RLock()
	models, rev := m.models, m.state.Revision
	m.mu.RUnlock()
	w.Header().Set("X-Weir-Revision", fmt.Sprint(rev))
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, models)
}
