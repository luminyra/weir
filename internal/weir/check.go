package weir

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"

	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/go/leavers"

	"github.com/luminyra/weir/internal/config"
)

// Check checks the configuration that args name and says so on stdout. The
// sealing key is read as well, without which weir does not start. With keys in
// ward.secret_keys it asks ward about them; nothing else is connected to.
func Check(ctx context.Context, args []string, o Options, stdout io.Writer) error {
	cfg, err := config.Load(args, o.Lookup, stdout)
	if err != nil {
		return err
	}
	if _, err := cfg.Secrets.Keyring(); err != nil {
		return srv.UsageError(err)
	}
	if len(cfg.Ward.SecretKeys) > 0 {
		if err := confirmKeys(ctx, cfg, o); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(stdout, "configuration ok")
	return err
}

// confirmKeys asks ward whether each of ward.secret_keys is its app's, and only
// reads. That ward does not answer is an error of its own, which says nothing
// of the key.
func confirmKeys(ctx context.Context, cfg config.Config, o Options) error {
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	id, err := workload.New(cfg.Identity, "weir", sl.New(out, cfg.Log))
	if err != nil {
		return srv.UsageError(fmt.Errorf("identity: %w", err))
	}
	for _, app := range slices.Sorted(maps.Keys(cfg.Ward.SecretKeys)) {
		err := leavers.Checker{Ward: wardHTTP(cfg.Ward), App: app, Key: cfg.Ward.SecretKeys[app], Client: wardClient(id)}.ConfirmReader(ctx)
		switch {
		case errors.Is(err, leavers.ErrKey), errors.Is(err, leavers.ErrUsage):
			return srv.UsageError(fmt.Errorf("ward.secret_keys: %w", err))
		case err != nil:
			return fmt.Errorf("the configuration is well formed, but whether the key of %q in ward.secret_keys only reads is not known; check again when ward answers: %w", app, err)
		}
	}
	return nil
}

// wardClient calls ward's HTTP side with weir's identity, or as anybody without
// one.
func wardClient(id *workload.Identity) *http.Client {
	if id == nil {
		return nil
	}
	return id.HTTPClient("ward")
}
