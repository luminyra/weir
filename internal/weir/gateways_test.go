package weir

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGatewayAdmission(t *testing.T) {
	var node gatewayNode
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
	node.revision.Store(1)
	node.failed.Store(true)
	refuse()
	node.failed.Store(false)
	expired := now.Add(-16 * time.Second)
	node.seen.Store(&expired)
	refuse()
	node.seen.Store(&now)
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
