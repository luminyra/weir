package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"text/tabwriter"

	"github.com/luminyra/toll"
)

type usageReport struct {
	Rows []struct {
		Group        string      `json:"group"`
		Name         string      `json:"name"`
		Requests     int64       `json:"requests"`
		Errors       int64       `json:"errors"`
		InputTokens  int64       `json:"input_tokens"`
		CacheRead    int64       `json:"cache_read_tokens"`
		CacheWrite   int64       `json:"cache_write_tokens"`
		OutputTokens int64       `json:"output_tokens"`
		AudioTokens  int64       `json:"audio_tokens"`
		AudioSeconds int64       `json:"audio_seconds"`
		Characters   int64       `json:"characters"`
		Cost         toll.Amount `json:"cost"`
	} `json:"rows"`
	TotalCost     toll.Amount `json:"total_cost"`
	TotalRequests int64       `json:"total_requests"`
}

// Usage runs "weir usage": a member's own spending, or everyone's with
// -all and an admin key.
func Usage(ctx context.Context, args []string, env Env) error {
	var conn connection
	fs := newFlags("weir usage", env)
	conn.flags(fs, env)
	by := fs.String("by", "", "group by member, application, project, key, route, provider, credential, model, day or session")
	from := fs.String("from", "", "start, RFC 3339 or YYYY-MM-DD; default 30 days ago")
	to := fs.String("to", "", "end, RFC 3339 or YYYY-MM-DD; default now")
	all := fs.Bool("all", false, "everyone's usage (admin keys)")
	member := fs.String("member", "", "one member's usage (admin keys)")
	application := fs.String("application", "", "one application (admin keys)")
	project := fs.String("project", "", "one project's usage (admin keys)")
	session := fs.String("session", "", "one client session's usage")
	asJSON := fs.Bool("json", false, "print JSON, the same as -o json")
	format := outputFlag(fs, env)
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if err := checkFormat(*format); err != nil {
		return err
	}
	c, err := conn.client(env)
	if err != nil {
		return err
	}
	q := url.Values{}
	for k, v := range map[string]string{"by": *by, "from": *from, "to": *to, "member": *member, "application": *application, "project": *project, "session": *session} {
		if v != "" {
			q.Set(k, v)
		}
	}
	path := "/weir/v1/me/usage"
	if *all || *application != "" || *member != "" || *project != "" {
		path = "/weir/v1/admin/usage"
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if *asJSON || *format == formatJSON {
		return printJSON(env.Stdout, data)
	}
	var rep usageReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	speech := false
	for _, r := range rep.Rows {
		speech = speech || r.AudioTokens > 0 || r.AudioSeconds > 0 || r.Characters > 0
	}
	if speech {
		fmt.Fprintln(tw, "GROUP\tREQUESTS\tERRORS\tINPUT\tCACHE READ\tCACHE WRITE\tOUTPUT\tAUDIO TOKENS\tAUDIO SECONDS\tCHARACTERS\tCOST (USD)\t")
	} else {
		fmt.Fprintln(tw, "GROUP\tREQUESTS\tERRORS\tINPUT\tCACHE READ\tCACHE WRITE\tOUTPUT\tCOST (USD)\t")
	}
	for _, r := range rep.Rows {
		g := r.Group
		if r.Name != "" {
			g = r.Name
		}
		if g == "" {
			g = "-"
		}
		if speech {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t\n", g, r.Requests, r.Errors, r.InputTokens, r.CacheRead, r.CacheWrite, r.OutputTokens,
				r.AudioTokens, r.AudioSeconds, r.Characters, r.Cost)
			continue
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t\n", g, r.Requests, r.Errors, r.InputTokens, r.CacheRead, r.CacheWrite, r.OutputTokens, r.Cost)
	}
	if speech {
		fmt.Fprintf(tw, "TOTAL\t%d\t\t\t\t\t\t\t\t\t%s\t\n", rep.TotalRequests, rep.TotalCost)
		return tw.Flush()
	}
	fmt.Fprintf(tw, "TOTAL\t%d\t\t\t\t\t\t%s\t\n", rep.TotalRequests, rep.TotalCost)
	return tw.Flush()
}
