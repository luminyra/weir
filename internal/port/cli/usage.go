package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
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
		ImageTokens  int64       `json:"image_tokens"`
		OutputImages int64       `json:"output_images"`
		Cost         toll.Amount `json:"cost"`
	} `json:"rows"`
	TotalCost     toll.Amount `json:"total_cost"`
	TotalRequests int64       `json:"total_requests"`
	Next          string      `json:"next"`
}

// Usage runs "weir usage": a member's own spending, everyone's with -all
// and an admin key, or that of an application's end users with its own
// key.
func Usage(ctx context.Context, args []string, env Env) error {
	var conn connection
	fs := newFlags("weir usage", env)
	conn.flags(fs, env)
	by := fs.String("by", "", "group by member, application, project, key, route, provider, credential, model, day, session or end_user")
	from := fs.String("from", "", "start, RFC 3339 or YYYY-MM-DD; default 30 days ago")
	to := fs.String("to", "", "end, RFC 3339 or YYYY-MM-DD; default now")
	all := fs.Bool("all", false, "everyone's usage (admin keys)")
	member := fs.String("member", "", "one member's usage (admin keys)")
	application := fs.String("application", "", "one application (admin keys)")
	project := fs.String("project", "", "one project's usage (admin keys)")
	session := fs.String("session", "", "one client session's usage")
	endUsers := fs.Bool("end-users", false, "what your application's end users used, by end user, day or model (the application's own key)")
	endUser := fs.String("end-user", "", "one end user's usage, of your application or of -application")
	limit := fs.Int("limit", 0, "end users a page; default 50")
	after := fs.String("after", "", "the cursor a page of end users printed")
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
	for k, v := range map[string]string{"by": *by, "from": *from, "to": *to, "member": *member, "application": *application, "project": *project, "session": *session, "end_user": *endUser, "after": *after} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if *limit > 0 {
		q.Set("limit", strconv.Itoa(*limit))
	}
	path := "/weir/v1/me/usage"
	if *endUsers || *endUser != "" || *by == "end_user" {
		path = "/weir/v1/me/end-users/usage"
	}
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
	speech, images := false, false
	for _, r := range rep.Rows {
		speech = speech || r.AudioTokens > 0 || r.AudioSeconds > 0 || r.Characters > 0
		images = images || r.ImageTokens > 0 || r.OutputImages > 0
	}
	head, gap := "GROUP\tREQUESTS\tERRORS\tINPUT\tCACHE READ\tCACHE WRITE\tOUTPUT\t", "\t\t\t\t\t"
	if speech {
		head, gap = head+"AUDIO TOKENS\tAUDIO SECONDS\tCHARACTERS\t", gap+"\t\t\t"
	}
	if images {
		head, gap = head+"IMAGE TOKENS\tIMAGES\t", gap+"\t\t"
	}
	_, _ = fmt.Fprintln(tw, head+"COST (USD)\t")
	for _, r := range rep.Rows {
		g := r.Group
		if r.Name != "" {
			g = r.Name
		}
		if g == "" {
			g = "-"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t", plain(g), r.Requests, r.Errors, r.InputTokens, r.CacheRead, r.CacheWrite, r.OutputTokens)
		if speech {
			_, _ = fmt.Fprintf(tw, "%d\t%d\t%d\t", r.AudioTokens, r.AudioSeconds, r.Characters)
		}
		if images {
			_, _ = fmt.Fprintf(tw, "%d\t%d\t", r.ImageTokens, r.OutputImages)
		}
		_, _ = fmt.Fprintf(tw, "%s\t\n", r.Cost)
	}
	_, _ = fmt.Fprintf(tw, "TOTAL\t%d\t%s%s\t\n", rep.TotalRequests, gap, rep.TotalCost)
	if err := tw.Flush(); err != nil {
		return err
	}
	if rep.Next != "" {
		_, _ = fmt.Fprintf(env.Stderr, "More: -after %s\n", plain(rep.Next))
	}
	return nil
}
