// Package weir is the composition root of the server. It loads the
// configuration, registers the adapters, the application services and the
// process in an ioc container, and runs the process with srv until its
// context ends. Each part is built from the container on first need:
// adapters.go holds the outbound adapters, usecases.go the application
// services, service.go the servers and background work, and runtime.go
// what keeps the gateway's configuration current.
package weir

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"

	"github.com/luminyra/weir/internal/config"
)

// Options are the parts of Run that a test or a main function chooses.
type Options struct {
	// Mode selects serve (default), control or gateway.
	Mode string
	// Version is reported in telemetry and the upstream User-Agent.
	Version string
	// Log receives the log; nil means standard error.
	Log io.Writer
	// Lookup reads the environment; nil means os.LookupEnv.
	Lookup func(string) (string, bool)
	// Started, when set, is called once every listener accepts, with the
	// bound address of each by name: "public" and "internal".
	Started func(map[string]net.Addr)
}

// Run serves until ctx ends. args are the command-line arguments.
func Run(ctx context.Context, args []string, o Options) (err error) {
	switch o.Mode {
	case "":
		o.Mode = "serve"
	case "serve", "control", "gateway":
	default:
		return srv.UsageError(errors.New("mode must be serve, control or gateway"))
	}
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	program := config.Program(o.Lookup)
	program.Output = out
	live, err := program.Watch[config.Config](args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return srv.UsageError(err)
	}
	cfg := live.Get()
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)

	c := ioc.New()
	Register(c, cfg, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	service, err := c.Resolve[*Service]()
	if err != nil {
		return err
	}
	service.Watch(live)
	return service.Run(ctx)
}

// Register adds everything weir is built from to c.
func Register(c *ioc.Container, cfg *config.Config, o Options, logger *slog.Logger) {
	c.Supply(cfg)
	c.Supply(o)
	c.Supply(logger)
	registerAdapters(c)
	registerUseCases(c)
	registerService(c)
}

// watch logs what a reload of the configuration file could not apply.
func watch(live *conf.Live[config.Config], logger *slog.Logger) {
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			logger.Warn("configuration change needs a restart", slog.Any("error", err))
			return
		}
		logger.Error("configuration not reloaded", slog.Any("error", err))
	})
}
