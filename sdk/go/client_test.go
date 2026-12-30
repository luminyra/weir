package weir_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/luminyra/toll"
	weir "github.com/luminyra/weir/sdk/go"
)

type token string

func (t token) Token(context.Context) (string, error) {
	if t == "none" {
		return "", errors.New("ward is away")
	}
	return string(t), nil
}

func client(t *testing.T, base http.RoundTripper) *weir.Client {
	t.Helper()
	c, err := weir.New(weir.ClientConfig{URL: "https://weir.test/", Tokens: token("a.b.c"), HTTP: &http.Client{Transport: base}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// says answers with a status and a body, and counts the questions.
func says(asked *atomic.Int32, status int, body string, header ...string) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		asked.Add(1)
		h := http.Header{}
		if len(header) == 2 {
			h.Set(header[0], header[1])
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
}

func file(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNew(t *testing.T) {
	for name, cfg := range map[string]weir.ClientConfig{
		"no URL":           {Tokens: token("a")},
		"unreadable":       {URL: "https://alice:secret@weir.test:port", Tokens: token("a")},
		"no host":          {URL: "models.example.com", Tokens: token("a")},
		"another scheme":   {URL: "ftp://weir.test", Tokens: token("a")},
		"a query":          {URL: "https://weir.test?a=b", Tokens: token("a")},
		"a user":           {URL: "https://alice:secret@weir.test", Tokens: token("a")},
		"in the clear":     {URL: "http://weir.test", Tokens: token("a")},
		"no tokens":        {URL: "https://weir.test"},
		"negative timeout": {URL: "https://weir.test", Tokens: token("a"), Timeout: -1},
	} {
		if _, err := weir.New(cfg); err == nil || strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := weir.New(weir.ClientConfig{URL: "http://weir.internal:8080", Insecure: true, Tokens: token("a")}); err != nil {
		t.Error(err)
	}
}

// testdata/costs.json is what weir answers: its own tests compare it too.
func TestCosts(t *testing.T) {
	c := client(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != "https://weir.test/weir/v1/app/costs/"+users || r.Header.Get("Authorization") != "Bearer a.b.c" {
			t.Errorf("asked %s %s, %v", r.Method, r.URL, r.Header)
		}
		return says(new(atomic.Int32), 200, file(t, "costs.json"))(r)
	}))
	got, err := c.Costs(t.Context(), users)
	if err != nil {
		t.Fatal(err)
	}
	if got.TraceID != users || got.Status != weir.Estimated || !got.Settled || got.Cost != 8_100_019 || !got.MayBeLow || got.RequestCount != 2 || len(got.Requests) != 2 {
		t.Errorf("%+v", got)
	}
	const id = "0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f"
	want := weir.Request{ID: id, CreatedAt: time.Date(2026, 12, 24, 3, 4, 5, 123456000, time.UTC), RequestID: "req-1", Route: "sonnet", HTTPStatus: 499,
		ErrorKind: "canceled", Status: weir.Estimated, Cost: 8*toll.Milli + 100*toll.Micro, MayBeLow: true, InputTokens: 700, CacheReadTokens: 1, CacheWriteTokens: 2,
		OutputTokens: 400, Duration: 1830 * time.Millisecond, ProjectID: id, MemberID: id, KeyID: "key-1", Session: "s-1"}
	if got.Requests[0] != want {
		t.Errorf("%+v, want %+v", got.Requests[0], want)
	}
	if got.Withheld != 19 || got.Requests[1].ErrorKind != weir.Withheld || got.Truncated() {
		t.Errorf("withheld %s", got.Withheld)
	}
}

// Whatever is not weir's word on the trace is an error, and never a cost of
// 0 or a trace without requests.
func TestAnswers(t *testing.T) {
	costs := func(status string, settled bool, total, one string) string {
		return fmt.Sprintf(`{"trace_id":%q,"status":%q,"settled":%t,"cost":%q,"withheld_cost":"0","request_count":1,"requests":[{"id":"r","cost_status":%q,"cost":%q}]}`, users, status, settled, total, status, one)
	}
	for name, test := range map[string]struct {
		status int
		body   string
		want   error
		asked  int32
	}{
		"free":                       {200, costs("exact", true, "0", "0"), nil, 1},
		"pending":                    {200, costs("pending", false, "0", "0"), nil, 1},
		"unknown":                    {200, costs("unknown", false, "0", "0"), nil, 1},
		"no record":                  {404, file(t, "no_record.json"), weir.ErrNoRecord, 1},
		"no route at a gateway":      {404, `{"title":"Not Found","status":404,"detail":"no route matches the request","code":"NOT_FOUND"}`, weir.ErrUnexpected, 1},
		"an older weir":              {404, "404 page not found\n", weir.ErrUnexpected, 1},
		"another service":            {404, `{"code":"NOT_FOUND","details":[{"reason":"TILL_NOT_FOUND"}]}`, weir.ErrUnexpected, 1},
		"bad request":                {400, `{"code":"INVALID_ARGUMENT","detail":"name the application in the application parameter"}`, weir.ErrUnexpected, 1},
		"nginx's own":                {499, "", weir.ErrUnexpected, 1},
		"broken":                     {500, "", weir.ErrUnavailable, 3},
		"token refused":              {401, `{}`, weir.ErrUnauthenticated, 1},
		"no role":                    {403, `{"code":"PERMISSION_DENIED","detail":"this token may not read the usage of an application"}`, weir.ErrForbidden, 1},
		"redirect":                   {302, "", weir.ErrUnexpected, 1},
		"no content":                 {204, "", weir.ErrUnexpected, 1},
		"too many":                   {429, "", weir.ErrUnavailable, 3},
		"away":                       {502, "<html>", weir.ErrUnavailable, 3},
		"a page":                     {200, "<html>", weir.ErrUnexpected, 1},
		"nothing":                    {200, "", weir.ErrUnexpected, 1},
		"empty":                      {200, "{}", weir.ErrUnexpected, 1},
		"too long":                   {200, costs("exact", true, "0", "0") + strings.Repeat(" ", 4<<20), weir.ErrUnexpected, 1},
		"another trace":              {200, strings.Replace(costs("exact", true, "0", "0"), users, "0af7651916cd43dd8448eb211c80319c", 1), weir.ErrUnexpected, 1},
		"a new status":               {200, costs("disputed", false, "0", "0"), weir.ErrUnexpected, 1},
		"settled while pending":      {200, costs("pending", true, "0", "0"), weir.ErrUnexpected, 1},
		"not said to be settled":     {200, strings.Replace(costs("exact", true, "0", "0"), `"settled":true,`, "", 1), weir.ErrUnexpected, 1},
		"no cost":                    {200, strings.Replace(costs("exact", true, "7", "0"), `"cost":"7",`, "", 1), weir.ErrUnexpected, 1},
		"no cost of a request":       {200, strings.Replace(costs("exact", true, "0", "7"), `,"cost":"7"`, "", 1), weir.ErrUnexpected, 1},
		"a number":                   {200, strings.Replace(costs("exact", true, "7", "0"), `"cost":"7"`, `"cost":7.1`, 1), weir.ErrUnexpected, 1},
		"negative":                   {200, costs("exact", true, "-1", "0"), weir.ErrUnexpected, 1},
		"finer than a nano-dollar":   {200, costs("exact", true, "0.0000000001", "0"), weir.ErrUnexpected, 1},
		"more than fits":             {200, costs("exact", true, "10000000000", "0"), weir.ErrUnexpected, 1},
		"a request under the total":  {200, costs("exact", true, "2", "1"), weir.ErrUnexpected, 1},
		"a surer request":            {200, strings.Replace(costs("estimated", true, "0", "0"), `"cost_status":"estimated"`, `"cost_status":"exact"`, 1), weir.ErrUnexpected, 1},
		"a less sure request":        {200, strings.Replace(costs("exact", true, "0", "0"), `"cost_status":"exact"`, `"cost_status":"pending"`, 1), weir.ErrUnexpected, 1},
		"not said to be withheld":    {200, strings.Replace(costs("exact", true, "7", "7"), `"withheld_cost":"0",`, "", 1), weir.ErrUnexpected, 1},
		"negative withheld":          {200, strings.Replace(costs("exact", true, "7", "7"), `"withheld_cost":"0"`, `"withheld_cost":"-1"`, 1), weir.ErrUnexpected, 1},
		"more withheld than cost":    {200, strings.Replace(costs("exact", true, "7", "7"), `"withheld_cost":"0"`, `"withheld_cost":"8"`, 1), weir.ErrUnexpected, 1},
		"withheld by no request":     {200, strings.Replace(costs("exact", true, "7", "7"), `"withheld_cost":"0"`, `"withheld_cost":"7"`, 1), weir.ErrUnexpected, 1},
		"a withheld one not counted": {200, strings.Replace(costs("exact", true, "7", "7"), `"id":"r"`, `"id":"r","error_kind":"usage_unavailable"`, 1), weir.ErrUnexpected, 1},
		"a request over the total":   {200, costs("exact", true, "1", "2"), weir.ErrUnexpected, 1},
		"no requests":                {200, `{"trace_id":"` + users + `","status":"exact","settled":true,"cost":"0","request_count":0,"requests":[]}`, weir.ErrUnexpected, 1},
		"more requests than counted": {200, strings.Replace(costs("exact", true, "0", "0"), `"request_count":1`, `"request_count":0`, 1), weir.ErrUnexpected, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			var asked atomic.Int32
			got, err := client(t, says(&asked, test.status, test.body)).Costs(t.Context(), users)
			if !errors.Is(err, test.want) || asked.Load() != test.asked || err != nil && got.TraceID != "" {
				t.Errorf("%s: %+v, %v after %d questions; want %v after %d", name, got, err, asked.Load(), test.want, test.asked)
			}
			if e, ok := errors.AsType[*weir.Error](err); ok && e.Status != test.status {
				t.Errorf("%s: status %d", name, e.Status)
			}
			if name == "no role" && !strings.Contains(err.Error(), "may not read the usage") {
				t.Errorf("%s: %v does not say why", name, err)
			}
		})
	}
}

// Of a long trace the totals are of more than is listed, but of no less.
func TestTruncated(t *testing.T) {
	long := func(status, cost, withheld, listed string) string {
		return fmt.Sprintf(`{"trace_id":%q,"status":%q,"settled":%t,"cost":%q,"withheld_cost":%q,"request_count":101,"requests":[{"id":"r","cost_status":%q,"cost":"1","error_kind":"usage_unavailable"}]}`,
			users, status, weir.Status(status).Settled(), cost, withheld, listed)
	}
	for name, test := range map[string]struct {
		body string
		ok   bool
	}{
		"more":            {long("unknown", "9", "3", "exact"), true},
		"less":            {long("exact", "0.5", "0.5", "exact"), false},
		"less withheld":   {long("exact", "9", "0.5", "exact"), false},
		"more withheld":   {long("exact", "9", "10", "exact"), false},
		"surer than some": {long("exact", "9", "3", "estimated"), false},
	} {
		got, err := client(t, says(new(atomic.Int32), 200, test.body)).Costs(t.Context(), users)
		if test.ok != (err == nil) || !test.ok && !errors.Is(err, weir.ErrUnexpected) || test.ok && (!got.Truncated() || got.Withheld != 3*toll.Dollar) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

// An answer may be as long as the limit, and what an error quotes is short.
func TestLongAnswers(t *testing.T) {
	body := file(t, "costs.json")
	body += strings.Repeat(" ", 4<<20-len(body))
	if _, err := client(t, says(new(atomic.Int32), 200, body)).Costs(t.Context(), users); err != nil {
		t.Error(err)
	}
	if _, err := client(t, says(new(atomic.Int32), 200, body+" ")).Costs(t.Context(), users); !errors.Is(err, weir.ErrUnexpected) || !strings.Contains(err.Error(), "bytes") {
		t.Errorf("one byte more: %v", err)
	}
	long := strings.Repeat("é", 5000)
	_, err := client(t, says(new(atomic.Int32), 403, `{"code":"`+long+`","detail":"`+long+`x","details":[{"reason":"`+long+`"}]}`)).Costs(t.Context(), users)
	e, ok := errors.AsType[*weir.Error](err)
	if !ok || len(err.Error()) > 1200 || len(e.Code) > 1030 || len(e.Reason) > 1030 || !utf8.ValidString(err.Error()) || !strings.HasSuffix(e.Message, "é…") {
		t.Errorf("%d bytes: %v", len(err.Error()), err)
	}
}

func TestInvalidTrace(t *testing.T) {
	var asked atomic.Int32
	c := client(t, says(&asked, 200, "{}"))
	for _, id := range []string{"", "nope", strings.ToUpper(users), strings.Repeat("0", 32), users + "/../../me", users[:31] + "?"} {
		if _, err := c.Costs(t.Context(), id); !errors.Is(err, weir.ErrInvalid) || asked.Load() != 0 {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestToken(t *testing.T) {
	var asked atomic.Int32
	for _, tok := range []token{"", "none"} {
		c, err := weir.New(weir.ClientConfig{URL: "https://weir.test", Tokens: tok, HTTP: &http.Client{Transport: says(&asked, 200, "{}")}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Costs(t.Context(), users); !errors.Is(err, weir.ErrToken) || asked.Load() != 0 {
			t.Errorf("%q: %v", tok, err)
		}
	}
}

func TestRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		none := file(t, "no_record.json")
		c := client(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			switch asked.Load() {
			case 0:
				asked.Add(1)
				return nil, errors.New("reset")
			case 1:
				return says(&asked, 503, "", "Retry-After", "2")(r)
			}
			return says(&asked, 404, none)(r)
		}))
		start := time.Now()
		if _, err := c.Costs(t.Context(), users); !errors.Is(err, weir.ErrNoRecord) || asked.Load() != 3 {
			t.Errorf("%v after %d", err, asked.Load())
		}
		if d := time.Since(start); d < 2*time.Second || d > 3*time.Second {
			t.Errorf("weir asked for 2 seconds and got %s", d)
		}
	})
	// There is no time for what weir asks for.
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		start := time.Now()
		_, err := client(t, says(&asked, 503, "", "Retry-After", "60")).Costs(t.Context(), users)
		if !errors.Is(err, weir.ErrUnavailable) || asked.Load() != 1 || time.Since(start) != 0 {
			t.Errorf("%v after %d and %s", err, asked.Load(), time.Since(start))
		}
	})
}

func TestTimeouts(t *testing.T) {
	hang := func(asked *atomic.Int32) roundTrip {
		return func(r *http.Request) (*http.Response, error) {
			asked.Add(1)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
	}
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		start := time.Now()
		_, err := client(t, hang(&asked)).Costs(t.Context(), users)
		if !errors.Is(err, weir.ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) || asked.Load() != 3 || time.Since(start) > 8*time.Second {
			t.Errorf("%v after %d and %s", err, asked.Load(), time.Since(start))
		}
	})
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int32
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		if _, err := client(t, hang(&asked)).Costs(ctx, users); !errors.Is(err, context.Canceled) || asked.Load() != 1 {
			t.Errorf("canceled: %v after %d", err, asked.Load())
		}
	})
	// The body stops half way.
	synctest.Test(t, func(t *testing.T) {
		c := client(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(io.MultiReader(strings.NewReader("{"), broken{}))}, nil
		}))
		if _, err := c.Costs(t.Context(), users); !errors.Is(err, weir.ErrUnavailable) {
			t.Error(err)
		}
	})
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestCheck(t *testing.T) {
	var asked atomic.Int32
	if err := client(t, says(&asked, 404, file(t, "no_record.json"))).Check(t.Context()); err != nil {
		t.Error(err)
	}
	if err := client(t, says(&asked, 404, "404 page not found\n")).Check(t.Context()); !errors.Is(err, weir.ErrUnexpected) {
		t.Error(err)
	}
	if err := client(t, says(&asked, 403, "")).Check(t.Context()); !errors.Is(err, weir.ErrForbidden) {
		t.Error(err)
	}
}

// The token does not follow a redirect.
func TestRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			t.Error("the redirect was followed")
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	c, err := weir.New(weir.ClientConfig{URL: srv.URL, Insecure: true, Tokens: token("a.b.c")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Costs(t.Context(), users); !errors.Is(err, weir.ErrUnexpected) {
		t.Error(err)
	}
}
