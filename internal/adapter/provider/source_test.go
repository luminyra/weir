package provider

import (
	"testing"
	"time"
)

func TestSourceCleanup(t *testing.T) {
	w := &Wire{sources: map[string]tokenSource{"old": {}, "live": {used: time.Now()}}}
	_, _ = w.source("", nil)
	if _, ok := w.sources["live"]; !ok || len(w.sources) != 1 {
		t.Fatalf("sources %+v", w.sources)
	}
}
