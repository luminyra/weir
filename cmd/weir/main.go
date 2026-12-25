// Command weir is a model gateway for a team: one endpoint and one key per
// member for the OpenAI, Anthropic and Gemini APIs, routed to the team's
// providers with failover, budgets and usage accounting.
//
//	weir [serve] -config weir.toml          serve
//	weir check -config weir.toml            validate the configuration and exit
//	weir migrate -config weir.toml          apply the database schema
//	weir keygen                             make a credential-sealing key
//	weir admin bootstrap -config weir.toml  create the first admin and key
//	weir admin <resource> <command>         manage weir over its admin API
//	weir user delete APP [ID...] [-yes]     turn off members whom ward deleted without weir hearing of it
//	weir usage                              show spending
//	weir me keys create name=laptop         make a key for yourself with a ward token
//	weir connect claude-code|codex          point a coding tool at weir
//	weir version                            print the version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"

	"github.com/luminyra/weir/internal/adapter/persistence"
	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/members"
	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/port/cli"
	"github.com/luminyra/weir/internal/port/gateway"
	"github.com/luminyra/weir/internal/weir"
)

func main() {
	srv.Main(func(ctx context.Context) error { return run(ctx, os.Args[1:], cli.DefaultEnv()) })
}

func run(ctx context.Context, args []string, env cli.Env) error {
	command := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	var err error
	switch command {
	case "serve":
		return weir.Run(ctx, args, weir.Options{Version: srv.Version(), Lookup: env.Lookup, Log: env.Stderr})
	case "check":
		err = check(args, env)
	case "migrate":
		err = migrate(ctx, args, env)
	case "keygen":
		err = keygen(env.Stdout)
	case "admin":
		if len(args) > 0 && args[0] == "bootstrap" {
			err = bootstrap(ctx, args[1:], env)
		} else {
			err = cli.Admin(ctx, args, env)
		}
	case "user":
		if len(args) == 0 || args[0] != "delete" {
			return srv.UsageError(errors.New("usage: weir user delete APP [ID...] [-yes] [-config weir.toml]"))
		}
		return weir.DeleteUsers(ctx, args[1:], weir.Options{Version: srv.Version(), Lookup: env.Lookup, Log: env.Stderr}, env.Stdout)
	case "usage":
		err = cli.Usage(ctx, args, env)
	case "me":
		err = cli.Me(ctx, args, env)
	case "connect":
		err = cli.Connect(ctx, args, env)
	case "version":
		_, err = fmt.Fprintln(env.Stdout, srv.Version())
	case "help", "-h":
		_, err = io.WriteString(env.Stdout, help)
	default:
		_, _ = io.WriteString(env.Stderr, help)
		err = fmt.Errorf("%w: unknown command %q", cli.ErrUsage, command)
	}
	if errors.Is(err, cli.ErrUsage) {
		return srv.UsageError(err)
	}
	return err
}

const help = `usage: weir <command> [flags]

  serve      serve the model and admin APIs (the default)
  check      validate the configuration and exit
  migrate    apply the database schema
  keygen     print a new key for secrets.key
  admin      bootstrap, or manage members, keys, providers, routes and budgets
  user       turn off members whom ward deleted without weir hearing of it
  usage      show spending
  me         your own keys and budgets; with a ward token, make and revoke keys
  connect    point Claude Code or Codex at weir
  version    print the version

Run a command with -h for its flags.
`

// check validates the configuration and connects to nothing. The sealing key
// is read as well, without which weir does not start.
func check(args []string, env cli.Env) error {
	cfg, err := config.Load(args, env.Lookup, env.Stdout)
	if err != nil {
		return err
	}
	if _, err := cfg.Secrets.Keyring(); err != nil {
		return srv.UsageError(err)
	}
	_, err = fmt.Fprintln(env.Stdout, "configuration ok")
	return err
}

func migrate(ctx context.Context, args []string, env cli.Env) error {
	cfg, err := config.Load(args, env.Lookup, env.Stderr)
	if err != nil {
		return err
	}
	db, st, err := persistence.Open(cfg.Database, nil, nil)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := persistence.MigrateAll(ctx, db, st); err != nil {
		return err
	}
	_, err = fmt.Fprintln(env.Stdout, "schema up to date")
	return err
}

func keygen(w io.Writer) error {
	_, err := fmt.Fprintln(w, safe.GenerateKey())
	return err
}

// bootstrap creates the first admin member and an admin key, straight in
// the database.
func bootstrap(ctx context.Context, args []string, env cli.Env) error {
	fs := flag.NewFlagSet("weir admin bootstrap", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	name := fs.String("name", "admin", "name of the admin member")
	email := fs.String("email", "", "email of the admin member")
	configFile := fs.String("config", "", "configuration file (WEIR_CONFIG)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var confArgs []string
	if *configFile != "" {
		confArgs = []string{"-config", *configFile}
	}
	cfg, err := config.Load(confArgs, env.Lookup, env.Stderr)
	if err != nil {
		return err
	}
	db, st, err := persistence.Open(cfg.Database, nil, nil)
	if err != nil {
		return err
	}
	defer db.Close()
	if cfg.Migrate {
		if err := persistence.MigrateAll(ctx, db, st); err != nil {
			return err
		}
	}
	svc := members.Service{Repo: st, Changes: &changes.Service{Store: st}, Prefix: gateway.KeyPrefix, Ward: cfg.Ward.Enabled()}
	raw, m, err := svc.Bootstrap(ctx, *name, *email)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(env.Stdout, "admin member %q created.\nadmin key (shown once): %s\n", m.Name, raw)
	return err
}
