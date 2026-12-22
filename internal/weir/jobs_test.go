package weir

import (
	"testing"
	"time"
)

func TestAtStart(t *testing.T) {
	s := atStart(time.Hour)
	start := time.Date(2026, 12, 23, 4, 20, 0, 0, time.UTC)
	first := s.Next(start)
	if first.Sub(start) > time.Second || !first.After(start) {
		t.Errorf("first run at %s", first)
	}
	if next := s.Next(first); !next.Equal(start.Truncate(time.Hour).Add(time.Hour)) {
		t.Errorf("then at %s", next)
	}
}
