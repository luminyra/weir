package weir

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/luminyra/ioc"

	"github.com/luminyra/weir/internal/config"
)

// weir starts without NATS, but not with a credentials file that is missing.
func TestNATSConnection(t *testing.T) {
	for _, tc := range []struct{ creds, want string }{{"", ""}, {t.TempDir() + "/missing", "ward.events: nats:"}} {
		cfg := &config.Config{Ward: config.Ward{Events: config.WardEvents{URL: "nats://127.0.0.1:1", CredsFile: tc.creds}}}
		c := ioc.New()
		Register(c, cfg, Options{}, slog.New(slog.DiscardHandler))
		_, err := c.Resolve[natsConn]()
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("credentials %q: %v", tc.creds, err)
		}
		if err := c.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}
}
