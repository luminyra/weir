package admin

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/trans"

	"github.com/luminyra/weir/internal/application/page"
)

func badRequest(msg string) error {
	return errs.New(msg, trans.Status(trans.InvalidArgument), errs.Public.Attr(msg))
}

// badGateway reports that an upstream failed, as 502 with a message.
func badGateway(msg string) error { return gatewayError(msg) }

// gatewayError is an upstream's failure, which the client sees as 502
// with its message; trans has no code that maps to 502.
type gatewayError string

func (e gatewayError) Error() string { return string(e) }

// Problem is the error's public form.
func (e gatewayError) Problem() *trans.Problem {
	return &trans.Problem{Status: http.StatusBadGateway, Code: trans.Unavailable, Message: string(e)}
}

const maxBody = 1 << 20

// readBody reads a JSON request body.
func readBody(r *http.Request) ([]byte, error) {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		return nil, errs.New("not JSON", trans.Status(trans.InvalidArgument), errs.Public.Attr("send application/json"))
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, badRequest("cannot read the request body")
	}
	if len(data) > maxBody {
		return nil, badRequest("request body too large")
	}
	if !jsontext.Value(data).IsValid() {
		return nil, badRequest("request body is not valid JSON")
	}
	return data, nil
}

// decode reads a JSON body into v; for PATCH, v holds the current record
// and the body's members replace its fields.
func decode(r *http.Request, v any) error {
	data, err := readBody(r)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	return nil
}

// jsonMembers lists the top-level members of a JSON object body.
func jsonMembers(data []byte) map[string]bool {
	var m map[string]jsontext.Value
	_ = json.Unmarshal(data, &m)
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// bodyPatch is a partial change in a JSON request body, read when it is
// first needed.
type bodyPatch struct {
	r    *http.Request
	data []byte
	err  error
	read bool
}

func (p *bodyPatch) body() ([]byte, error) {
	if !p.read {
		p.data, p.err = readBody(p.r)
		p.read = true
	}
	return p.data, p.err
}

// Fields lists the top-level members of the body.
func (p *bodyPatch) Fields() (map[string]bool, error) {
	data, err := p.body()
	if err != nil {
		return nil, err
	}
	return jsonMembers(data), nil
}

// Apply sets the body's members on v.
func (p *bodyPatch) Apply(v any) error {
	data, err := p.body()
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v, json.RejectUnknownMembers(true)); err != nil {
		return badRequest("request body does not fit: " + err.Error())
	}
	return nil
}

func reply(w http.ResponseWriter, status int, v any) error { return trans.WriteJSON(w, status, v) }

// pageQuery reads limit and after, the cursor of the previous page.
func pageQuery(r *http.Request) (page.Query, error) {
	q := page.Query{After: r.URL.Query().Get("after")}
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return q, badRequest("limit must be a positive number")
		}
		q.Limit = min(n, page.Max)
	}
	return q, nil
}

// replyPage writes a page as {name: items, "next": cursor}, without next
// on the last page.
func replyPage[T any](w http.ResponseWriter, name string, p page.Page[T]) error {
	body := map[string]any{name: p.Items}
	if p.Next != "" {
		body["next"] = p.Next
	}
	return reply(w, http.StatusOK, body)
}

// timeRange reads from and to, RFC 3339 or YYYY-MM-DD; the default is the
// last 30 days.
func (a *API) timeRange(r *http.Request) (time.Time, time.Time, error) {
	now := a.now()
	from, err := timeParam(r, "from", now.AddDate(0, 0, -30))
	if err != nil {
		return from, now, err
	}
	to, err := timeParam(r, "to", now.Add(time.Minute))
	return from, to, err
}

// timeParam reads the time of a query parameter, RFC 3339 or YYYY-MM-DD, or
// returns fallback without one.
func timeParam(r *http.Request, name string, fallback time.Time) (time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return fallback, nil
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return fallback, badRequest(name + " must be RFC 3339 or YYYY-MM-DD")
}
