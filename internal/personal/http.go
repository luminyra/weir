package personal

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/luminyra/weir/internal/domain"
)

// The control API, which only the local operator may call, and the
// quotas, which the personal key reads and the control API repeats for
// the console.
const (
	controlPath       = "/personal/accounts"
	modelsPath        = "/personal/models"
	controlQuotasPath = "/personal/quotas"
	quotasPath        = "/v1/quotas"
)

// ServeHTTP serves the control API, the quotas, and the model APIs
// through the gateway.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch path := r.URL.Path; {
	case path == modelsPath || path == controlQuotasPath || path == controlPath || strings.HasPrefix(path, controlPath+"/"):
		s.serveControl(w, r)
	case path == quotasPath:
		s.serveQuotas(w, r)
	default:
		s.gw.ServeHTTP(w, r)
	}
}

func (s *Server) serveControl(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.Authorized(r) {
		http.Error(w, "invalid control key", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case modelsPath:
		s.serveModels(w, r)
	case controlQuotasPath:
		s.answerQuotas(w, r)
	default:
		s.serveAccounts(w, r)
	}
}

// serveAccounts lists the mounted accounts, after mounting or unmounting
// the one a PUT or a DELETE names.
func (s *Server) serveAccounts(w http.ResponseWriter, r *http.Request) {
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
		if err := s.change(r.Context(), ref, r.Method == http.MethodPut); err != nil {
			switch {
			case errors.Is(err, domain.ErrConflict):
				http.Error(w, "pool revision changed", http.StatusConflict)
			case errors.Is(err, errUnsaved):
				http.Error(w, "cannot save pool", http.StatusServiceUnavailable)
			default:
				http.Error(w, err.Error(), http.StatusBadRequest)
			}
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	names, rev := s.pool.names(), s.pool.state.Revision
	s.mu.RUnlock()
	writeJSON(w, rev, names)
}

// serveModels lists the aliases, after replacing them with those a PUT
// carries.
func (s *Server) serveModels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var models []string
		if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 1<<20), &models); err != nil {
			http.Error(w, "expected a JSON list of alias=provider/model strings", http.StatusBadRequest)
			return
		}
		if err := s.setModels(r.Context(), models); err != nil {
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
	s.mu.RLock()
	models, rev := s.pool.state.Models, s.pool.state.Revision
	s.mu.RUnlock()
	writeJSON(w, rev, models)
}

// serveQuotas answers the quotas to the personal key.
func (s *Server) serveQuotas(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if p, err := s.gw.Authenticate(r); err != nil || (s.bootstrapKey != "" && p.Key.ID != s.bootstrapKey) {
		http.Error(w, "invalid API key", http.StatusUnauthorized)
		return
	}
	s.answerQuotas(w, r)
}

// answerQuotas lists the accounts' quota readings, after reading them
// again for a POST.
func (s *Server) answerQuotas(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !s.Refresh(r.Context()) {
			http.Error(w, "refresh already running", http.StatusConflict)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	data := make([]allowance, 0, len(s.pool.accounts))
	for _, sub := range s.pool.accounts {
		data = append(data, sub.report)
	}
	s.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, map[string]any{"data": data})
}

// writeJSON writes a control response: v, at the pool revision rev.
func writeJSON(w http.ResponseWriter, rev int64, v any) {
	w.Header().Set("X-Weir-Revision", fmt.Sprint(rev))
	w.Header().Set("Content-Type", "application/json")
	_ = json.MarshalWrite(w, v)
}
