package personal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/port/cli"
)

// usage prints the quota windows of each account in refs, the default
// profiles of the CLIs when there are none.
func usage(ctx context.Context, refs []string, env cli.Env) error {
	if len(refs) == 0 {
		refs = []string{"codex", "claude"}
	}
	var failures []error
	for _, ref := range refs {
		p, err := account(env.Home, ref)
		if err != nil {
			return err
		}
		if err := p.checkProfile(); err != nil {
			return err
		}
		a, err := p.read(ctx)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		if a.Unsupported {
			fmt.Fprintln(env.Stdout, ref, "does not provide auth.usage")
			continue
		}
		fmt.Fprintln(env.Stdout, strings.TrimSpace(ref+" "+a.Plan))
		for _, w := range a.Windows {
			fmt.Fprintf(env.Stdout, "  %-16s %g%% used, %g%% left", strings.TrimSpace(w.Name+" "+w.Model), w.Used, w.Remaining)
			if w.ResetsAt != nil {
				fmt.Fprint(env.Stdout, ", resets ", w.ResetsAt.Local().Format(time.RFC3339))
			}
			fmt.Fprintln(env.Stdout)
		}
	}
	return errors.Join(failures...)
}
