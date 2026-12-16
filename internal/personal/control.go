package personal

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/luminyra/weir/internal/port/cli"
)

// The management key never goes to a configurable hostname, a proxy or
// a redirect. A different port selects another local personal instance.
func control(ctx context.Context, args []string, env cli.Env) error {
	action, args := args[0], args[1:]
	fs := flag.NewFlagSet("weir auth "+action, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	port := fs.Int("port", 8787, "port of the running personal gateway")
	var ref string
	if action != "models" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		ref, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if action != "models" && ref == "" && fs.NArg() == 1 {
		ref = fs.Arg(0)
	} else if action != "models" && fs.NArg() != 0 {
		return fmt.Errorf("%w: expected one account", cli.ErrUsage)
	}
	if *port < 1 || *port > 65535 || env.Home == "" {
		return fmt.Errorf("%w: invalid home or port", cli.ErrUsage)
	}
	method, path := http.MethodGet, controlPath
	var body io.Reader
	if action == "models" {
		path = modelsPath
		if fs.NArg() != 0 {
			method = http.MethodPut
			data, err := json.Marshal(fs.Args())
			if err != nil {
				return err
			}
			body = bytes.NewReader(data)
		}
	} else if action != "mounted" {
		id, name, err := splitProfile(ref)
		if err != nil || !strings.Contains(ref, ":") || strings.ContainsAny(id, "/:?#\\") {
			return fmt.Errorf("%w: weir auth %s provider:profile [-port N]", cli.ErrUsage, action)
		}
		path += "/" + url.PathEscape(id+":"+name)
		method = http.MethodPut
		if action == "remove" {
			method = http.MethodDelete
		}
	} else if ref != "" {
		return fmt.Errorf("%w: weir auth mounted [-port N]", cli.ErrUsage)
	}
	token, err := os.ReadFile(controlFile(env.Home, *port))
	if err != nil {
		return fmt.Errorf("cannot find personal gateway on port %d, start weir personal -port %d: %w", *port, *port, err)
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", *port, path), body)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	client := http.Client{
		Timeout:       time.Minute,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("personal gateway: %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return err
	}
	if len(names) == 0 {
		fmt.Fprintln(env.Stdout, "No accounts mounted.")
	}
	for _, name := range names {
		fmt.Fprintln(env.Stdout, name)
	}
	return nil
}
