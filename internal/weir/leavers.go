package weir

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/luminyra/ward/sdk/go/leavers"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/adapter/ward"
	"github.com/luminyra/weir/internal/application/identity"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

// DeleteUsers looks for the users and machines of a ward app whom ward
// deleted without weir hearing of it, and with -yes turns their members off
// and revokes their keys, as the event would have. args are what follows
// "weir user delete": APP [ID...] [-yes] and the flags of the configuration.
func DeleteUsers(ctx context.Context, args []string, o Options, stdout io.Writer) (err error) {
	app, ids, yes, flags, err := leavers.Args(args)
	if err != nil {
		return srv.UsageError(fmt.Errorf("weir user delete: %w", err))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	cfg, err := config.Load(flags, o.Lookup, out)
	if err != nil {
		return err
	}
	if !slices.Contains(cfg.Ward.Apps, app) {
		return srv.UsageError(fmt.Errorf("weir lets nobody in from the app %q: name one of ward.apps", app))
	}
	key := cfg.Ward.SecretKeys[app]
	if key == "" {
		return srv.UsageError(fmt.Errorf("asking ward who is still there takes ward.secret_keys.%s, and ward.address with it", app))
	}
	// The report is for the operator; the log keeps to what goes wrong.
	cfg.Log.Level = slog.LevelWarn
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)
	c := ioc.New()
	Register(c, &cfg, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	store, err := c.Resolve[*persistence.Store]()
	if err != nil {
		return err
	}
	service, err := c.Resolve[*identity.Service]()
	if err != nil {
		return err
	}
	place, err := c.Resolve[membership]()
	if err != nil {
		return err
	}
	describe := func(ctx context.Context, id string) (string, error) {
		m, err := store.MemberByWard(ctx, app, id)
		if errors.Is(err, domain.ErrNotFound) {
			return "", leavers.ErrUnknown
		}
		if err != nil {
			return "", err
		}
		n, err := store.UsableKeys(ctx, m.ID)
		if err == nil && m.Disabled && n == 0 {
			err = leavers.ErrUnknown
		}
		return fmt.Sprintf("the access of member %q, keys to revoke: %d", m.Name, n), err
	}
	err = leavers.Sweep{
		Ward: wardHTTP(cfg.Ward), App: app, Key: key, Client: wardClient(place.identity), IDs: ids, Yes: yes, Out: stdout,
		Known:    func(ctx context.Context) ([]string, error) { return store.WardUsers(ctx, app) },
		Describe: describe,
		Delete: func(ctx context.Context, id string) (string, error) {
			what, err := describe(ctx, id)
			if errors.Is(err, leavers.ErrUnknown) {
				return "nothing, it was handled meanwhile", nil
			}
			if err != nil {
				return "", err
			}
			// The new revision tells the instances that serve.
			return what, service.UserChanged(ctx, access.ExternalUser{AppID: app, UserID: id, Deleted: true})
		},
	}.Run(ctx)
	if errors.Is(err, leavers.ErrUsage) {
		return srv.UsageError(err)
	}
	return err
}

// wardHTTP returns where ward serves HTTP: beside the keys at jwks_url, which
// is how weir reaches ward when the issuer is not reachable from it, else at
// the issuer.
func wardHTTP(w config.Ward) string {
	if origin, ok := strings.CutSuffix(w.JWKSURL, "/.well-known/jwks.json"); ok {
		return origin
	}
	return w.Issuer
}

// newAppGone turns off what weir has of an app, once ward says itself that it is
// gone.
func newAppGone(c *ioc.Container, id *identity.Service) ward.AppGone {
	directory := &apps.Directory{URL: wardHTTP(c.Need[*config.Config]().Ward), Client: wardClient(c.Need[membership]().identity)}
	return directory.WhenDeleted(id.AppDeleted, c.Need[*slog.Logger]())
}
