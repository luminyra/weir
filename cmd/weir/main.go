// Command weir is a model gateway for a team: one endpoint and one key per
// member for the OpenAI, Anthropic and Gemini APIs, routed to the team's
// providers with failover, budgets and usage accounting.
//
//	weir [serve] -config weir.yaml          serve
//	weir migrate -config weir.yaml          apply the database schema
//	weir keygen                             make a credential-sealing key
//	weir admin bootstrap -config weir.yaml  create the first admin and key
//	weir admin <resource> <command>         manage weir over its admin API
//	weir usage                              show spending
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
	"runtime/debug"
	"strings"

	"github.com/luminyra/weir/internal/domain/access"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/weir/internal/personal"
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
	case "personal":
		err = personal.Serve(ctx, args, env)
	case "auth":
		err = personal.Auth(ctx, args, env)
	case "serve":
		return weir.Run(ctx, args, weir.Options{Version: version(), Lookup: env.Lookup, Log: env.Stderr})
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
	case "usage":
		err = cli.Usage(ctx, args, env)
	case "connect":
		err = cli.Connect(ctx, args, env)
	case "version":
		_, err = fmt.Fprintln(env.Stdout, version())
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
  personal   serve local subscriptions and OpenCode providers on loopback
  auth       list | usage [REF ...] | login|status REF [method-index]
             mounted | add|remove provider:profile [-port N]
             REF is codex, claude or FILE.mjs, optionally followed by :profile
  migrate    apply the database schema
  keygen     print a new key for secrets.key
  admin      bootstrap, or manage members, keys, providers, routes and budgets
  usage      show spending
  connect    point Claude Code or Codex at weir
  version    print the version

Run a command with -h for its flags.
`

func migrate(ctx context.Context, args []string, env cli.Env) error {
	cfg, err := weir.Load(args, env.Lookup, env.Stderr)
	if err != nil {
		return err
	}
	db, st, err := weir.Open(&cfg, nil, nil)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := weir.Migrate(ctx, db, st); err != nil {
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
	config := fs.String("config", "", "configuration file (WEIR_CONFIG)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var confArgs []string
	if *config != "" {
		confArgs = []string{"-config", *config}
	}
	cfg, err := weir.Load(confArgs, env.Lookup, env.Stderr)
	if err != nil {
		return err
	}
	db, st, err := weir.Open(&cfg, nil, nil)
	if err != nil {
		return err
	}
	defer db.Close()
	if cfg.Migrate {
		if err := weir.Migrate(ctx, db, st); err != nil {
			return err
		}
	}
	if err := st.ClaimWorkspace(ctx, "team"); err != nil {
		return err
	}
	n, err := st.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return errors.New("weir already has an admin; create more keys with weir admin keys create")
	}
	raw, rec, err := seal.GenerateAPIKey(gateway.KeyPrefix)
	if err != nil {
		return err
	}
	m := access.Member{Name: *name, Email: *email, Role: access.RoleAdmin}
	k := access.Key{ID: rec.ID, Hash: rec.Hash, Name: "bootstrap", Admin: true}
	err = st.Tx(ctx, func(ctx context.Context) error {
		if err := st.CreateMember(ctx, &m); err != nil {
			return err
		}
		k.MemberID = m.ID
		return st.CreateKey(ctx, &k)
	})
	if err != nil {
		return err
	}
	_ = st.Notify(ctx) // a running weir learns of the member at once
	_, err = fmt.Fprintf(env.Stdout, "admin member %q created.\nadmin key (shown once): %s\n", m.Name, raw)
	return err
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "devel"
}
