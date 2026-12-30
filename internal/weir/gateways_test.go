package weir

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/application/gateways"
)

func TestGatewayAdmission(t *testing.T) {
	node := gatewayNode{retry: make(chan struct{}, 1)}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan int, 1)
	handler := node.admit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	call := func() int {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/v1/models", nil))
		return w.Code
	}
	refuse := func() {
		t.Helper()
		if got := call(); got != 503 {
			t.Errorf("admission returned %d", got)
		}
	}
	refuse()
	now := time.Now()
	node.seen.Store(&now)
	refuse()
	node.failed(errors.New("before the first release"))
	refuse()
	node.loaded(1, nil)
	if s := node.status(); s.Error || s.Reason != "" || s.Revision != 1 || s.ReleaseSchema != gateways.Schema {
		t.Errorf("status %+v", s)
	}
	expired := now.Add(-16 * time.Second)
	node.seen.Store(&expired)
	refuse()
	node.seen.Store(&now)
	// Contact found again: closed until a reload finished.
	node.lapses.Add(1)
	refuse()
	node.checked.Store(1)
	// A failed reload keeps the last good release serving, and says so.
	node.failed(errors.New("boom"))
	if s := node.status(); !s.Error || !strings.Contains(s.Reason, "boom") || s.Revision != 1 {
		t.Errorf("status %+v", s)
	}
	go func() { done <- call() }()
	select {
	case <-started:
	case <-done:
		t.Fatal("request refused")
	}
	node.draining.Store(true)
	refuse()
	if node.inflight.Load() != 1 || node.requests.Load() != 1 {
		t.Error("wrong counters while draining")
	}
	close(release)
	if <-done != 204 || node.inflight.Load() != 0 || node.requests.Load() != 1 {
		t.Error("lost admitted request")
	}
}
