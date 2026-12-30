package weir

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/luminyra/ioc"

	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/config"
)

// newWardCheck returns the job that, holding the ward lease, renewed for three
// intervals, brings the admins and machines among the members to how they stand
// at ward. It is nil when ward signs nobody in, or weir has no key to ask with.
func newWardCheck(c *ioc.Container, claim func(context.Context, time.Duration) (bool, error)) func(context.Context) error {
	cfg, logger := c.Need[*config.Config]().Ward, c.Need[*slog.Logger]()
	id, d := c.Need[*identity.Service](), c.Need[directory]().Directory
	if id == nil || cfg.CheckInterval == 0 {
		return nil
	}
	// An app that weir no longer takes tokens of may still have members.
	apps := slices.Clone(cfg.Apps)
	for app := range cfg.SecretKeys {
		if !slices.Contains(apps, app) {
			apps = append(apps, app)
		}
	}
	slices.Sort(apps)
	apps = slices.DeleteFunc(apps, func(app string) bool {
		if d != nil && cfg.SecretKeys[app] != "" {
			return false
		}
		logger.Warn("weir cannot ask ward about the members of an app: an admin whose role ends there keeps their admin keys until they sign in again; set ward.address and the app's key in ward.secret_keys", slog.String("app", app))
		return true
	})
	if len(apps) == 0 {
		return nil
	}
	return func(ctx context.Context) error {
		if ok, err := claim(ctx, 3*cfg.CheckInterval); err != nil || !ok {
			return err
		}
		return id.Check(ctx, d, apps)
	}
}
