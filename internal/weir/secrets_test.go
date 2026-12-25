package weir

import (
	"context"
	"io"
	"testing"

	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf/conftest"
	"github.com/luminyra/weir/internal/config"
)

// No secret of the configuration shows in the log or in an error, whether it
// is right, malformed or of the wrong type.
func TestHidesSecrets(t *testing.T) {
	noVars := func(string) (string, bool) { return "", false }
	conftest.HidesSecrets(t, conftest.Secrets[config.Config]{
		Program: config.Program(noVars),
		Encode:  toml.Marshal,
		Config: `
listen = "127.0.0.1:0"
internal.address = "127.0.0.1:0"
database.url = "postgres://weir:hunter2@127.0.0.1:1/weir"
secrets = { key = "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc=", previous.0 = "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc=" }
ward = { issuer = "https://ward.test", address = "127.0.0.1:1", apps = ["weir"], secret_keys.weir = "sk_1", webhook = { secrets = ["whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"], app_secrets.weir = ["whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"] }, events.url = "nats://nats:hunter2@127.0.0.1:1" }
safety.moderation = { enabled = true, url = "https://moderation.test/v1", key = "sk-1", on_failure = "open" }
alerts = { enabled = true, endpoints = [{ name = "ops", enabled = true, format = "standard", url = "https://user:hunter2@ops.test/hook", secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" }] }
`,
		Run: func(ctx context.Context, args []string, out io.Writer) error {
			return Run(ctx, args, Options{Log: out, Lookup: noVars})
		},
	})
}
