package config

import (
	"errors"
	"flag"
	"io"
	"os"

	"github.com/luminyra/conf"
	"github.com/luminyra/srv"
)

// Program returns how weir loads its configuration: the file that -config
// or WEIR_CONFIG names, then WEIR_* environment variables. A nil lookup
// reads the process environment.
func Program(lookup func(string) (string, bool)) conf.Program {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	return conf.Program{Name: "weir", Decode: Decode, Keys: "toml", Env: true, Lookup: lookup}
}

// Load reads the configuration once, writing help and errors to out.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	program := Program(lookup)
	program.Output = out
	cfg, err := program.Load[Config](args)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		err = srv.UsageError(err)
	}
	return cfg, err
}
