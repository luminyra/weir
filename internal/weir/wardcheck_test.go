package weir

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/ioc"

	"github.com/luminyra/weir/internal/adapter/ward"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/config"
)

func TestNewWardCheck(t *testing.T) {
	keys := map[string]string{"tools": "rk_1", "former": "rk_2"}
	for name, tt := range map[string]struct {
		cfg              config.Ward
		id               *identity.Service
		directory, check bool
		warns            string
	}{
		"standalone":    {},
		"turned off":    {config.Ward{Apps: []string{"tools"}, SecretKeys: keys}, &identity.Service{}, true, false, ""},
		"no address":    {config.Ward{Apps: []string{"tools"}, CheckInterval: time.Minute}, &identity.Service{}, false, false, "app=tools"},
		"every key":     {config.Ward{Apps: []string{"tools"}, SecretKeys: keys, CheckInterval: time.Minute}, &identity.Service{}, true, true, ""},
		"one key short": {config.Ward{Apps: []string{"tools", "ops"}, SecretKeys: keys, CheckInterval: time.Minute}, &identity.Service{}, true, true, "app=ops"},
	} {
		var log bytes.Buffer
		c := ioc.New()
		c.Provide(func(*ioc.Container) (*config.Config, error) { return &config.Config{Ward: tt.cfg}, nil })
		c.Provide(func(*ioc.Container) (*slog.Logger, error) { return slog.New(slog.NewTextHandler(&log, nil)), nil })
		c.Provide(func(*ioc.Container) (*identity.Service, error) { return tt.id, nil })
		c.Provide(func(*ioc.Container) (directory, error) {
			if !tt.directory {
				return directory{}, nil
			}
			return directory{&ward.Directory{}}, nil
		})
		var ttl time.Duration
		away := errors.New("no database")
		job := newWardCheck(c, func(_ context.Context, d time.Duration) (bool, error) { ttl = d; return false, away })
		if (job != nil) != tt.check || strings.Count(log.String(), "level=WARN") != min(len(tt.warns), 1) || !strings.Contains(log.String(), tt.warns) {
			t.Errorf("%s: a check %t, %s", name, job != nil, log.String())
			continue
		}
		// Without the lease ward is not asked: there is none here.
		if job != nil {
			if err := job(t.Context()); !errors.Is(err, away) || ttl != 3*time.Minute {
				t.Errorf("%s: %v, a lease of %s", name, err, ttl)
			}
		}
	}
}
