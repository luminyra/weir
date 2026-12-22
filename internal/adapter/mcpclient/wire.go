package mcpclient

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/luminyra/weir/internal/domain/mcp"
)

// readEvents reads an event stream up to the response to the request with
// an ID. Notifications but progress are ignored, and so are the requests
// a server of an earlier revision may send: weir offered it nothing.
func readEvents(r io.Reader, id int64, progress func(done, total float64)) (*message, error) {
	br := bufio.NewReader(r)
	var data []byte
	for {
		line, err := br.ReadBytes('\n')
		if err != nil && (err != io.EOF || len(line) == 0) {
			if err == io.EOF {
				err = errors.New("the stream ended without an answer")
			}
			return nil, err
		}
		line = bytes.TrimRight(line, "\r\n")
		if len(line) > 0 {
			if field, ok := bytes.CutPrefix(line, []byte("data")); ok && (len(field) == 0 || field[0] == ':') {
				field = bytes.TrimPrefix(bytes.TrimPrefix(field, []byte(":")), []byte(" "))
				data = append(append(data, field...), '\n')
			}
			continue // a comment or another field
		}
		if len(bytes.TrimSpace(data)) == 0 {
			// Nothing, or the empty event that lets a client resume.
			data = data[:0]
			continue
		}
		var m message
		if json.Unmarshal(data, &m) != nil {
			return nil, errors.New("an event is no JSON-RPC message")
		}
		data = data[:0:0]
		if m.answers(id) {
			return &m, nil
		}
		if m.Method == "notifications/progress" && progress != nil {
			var p struct {
				Token    jsontext.Value `json:"progressToken"`
				Progress float64        `json:"progress"`
				Total    float64        `json:"total"`
			}
			if json.Unmarshal(m.Params, &p) == nil && string(p.Token) == strconv.FormatInt(id, 10) {
				progress(p.Progress, p.Total)
			}
		}
	}
}

type wireTool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Input       map[string]any  `json:"inputSchema"`
	Output      any             `json:"outputSchema"`
	Annotations mcp.Annotations `json:"annotations"`
}

// tool returns the tool as weir offers it, or why it does not.
func (w wireTool) tool(modern bool) (mcp.Tool, string) {
	t := mcp.Tool{Name: w.Name, Title: w.Title, Description: w.Description, Input: w.Input, Annotations: w.Annotations}
	if !mcp.ToolName(w.Name) {
		return t, "the name is not 1 to 128 letters, digits, underscores, hyphens and dots"
	}
	if t.Input == nil {
		t.Input = map[string]any{"type": "object"}
	}
	if t.Input["type"] != "object" {
		return t, "the input schema is not of type object"
	}
	// A result of another shape is passed on as text.
	if out, ok := w.Output.(map[string]any); ok && out["type"] == "object" {
		t.Output = out
	}
	h := headerParams{names: map[string]bool{}}
	h.schema(t.Input, nil, true)
	if modern && h.problem != "" {
		return t, h.problem
	}
	t.Params = h.params
	return t, ""
}

// annotation is the schema keyword that puts an argument into a header.
const annotation = "x-mcp-header"

// headerParams collects the arguments a schema wants in headers and takes
// the annotations out of it: they are between weir and the server.
type headerParams struct {
	params  []mcp.Param
	names   map[string]bool
	problem string
}

// schema reads a schema; reachable says that only properties led to it.
func (h *headerParams) schema(s map[string]any, path []string, reachable bool) {
	if v, ok := s[annotation]; ok {
		delete(s, annotation)
		name, _ := v.(string)
		key := strings.ToLower(name)
		switch {
		case !mcp.Token(name):
			h.problem = annotation + " is no header name"
		case !reachable || len(path) == 0:
			h.problem = annotation + " stands where it is not allowed"
		case !primitive(s["type"]):
			h.problem = annotation + " is on a parameter that is no string, integer or boolean"
		case h.names[key]:
			h.problem = annotation + " names a header twice"
		default:
			h.names[key] = true
			h.params = append(h.params, mcp.Param{Header: name, Path: slices.Clone(path)})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s)) {
		switch key {
		case "default", "const", "enum", "examples", "required":
			continue // values, not schemas
		case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas":
			props, _ := s[key].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(props)) {
				if sub, ok := props[name].(map[string]any); ok {
					h.schema(sub, append(slices.Clone(path), name), reachable && key == "properties")
				}
			}
			continue
		}
		switch v := s[key].(type) {
		case map[string]any:
			h.schema(v, path, false)
		case []any:
			for _, item := range v {
				if sub, ok := item.(map[string]any); ok {
					h.schema(sub, path, false)
				}
			}
		}
	}
}

func primitive(t any) bool {
	switch v := t.(type) {
	case string:
		return v == "string" || v == "integer" || v == "boolean"
	case []any: // such as a string or null
		return len(v) == 2 && ((v[0] == "null" && primitive(v[1])) || (v[1] == "null" && primitive(v[0])))
	}
	return false
}

// paramHeaders sets the headers a tool wants from the arguments.
func paramHeaders(h http.Header, params []mcp.Param, args jsontext.Value) {
	for _, p := range params {
		v := args
		for _, name := range p.Path {
			var members map[string]jsontext.Value
			if v.Kind() != '{' || json.Unmarshal(v, &members) != nil {
				v = nil
				break
			}
			v = members[name]
		}
		switch v.Kind() {
		case '"':
			var s string
			if json.Unmarshal(v, &s) == nil {
				h.Set("Mcp-Param-"+p.Header, encodeHeader(s))
			}
		case '0', 't', 'f':
			h.Set("Mcp-Param-"+p.Header, string(v))
		}
	}
}

// encodeHeader makes a value safe for a header, in the base64 form of the
// protocol where plain ASCII would not do.
func encodeHeader(s string) string {
	plain := strings.TrimSpace(s) == s && (!strings.HasPrefix(s, "=?base64?") || !strings.HasSuffix(s, "?="))
	for i := range len(s) {
		plain = plain && s[i] >= ' ' && s[i] <= '~'
	}
	if plain {
		return s
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

// result reads the result of tools/call.
func result(a answer) (mcp.Result, error) {
	var w struct {
		ResultType string           `json:"resultType"`
		Content    []jsontext.Value `json:"content"`
		Structured jsontext.Value   `json:"structuredContent"`
		IsError    bool             `json:"isError"`
	}
	if err := json.Unmarshal(a.result, &w); err != nil {
		return mcp.Result{Bytes: a.bytes}, errors.New("the tool's result is not valid")
	}
	if w.ResultType != "" && w.ResultType != "complete" {
		return mcp.Result{Bytes: a.bytes}, errInput
	}
	out := mcp.Result{IsError: w.IsError, Bytes: a.bytes, Content: make([]mcp.Content, 0, len(w.Content))}
	for _, block := range w.Content {
		var c struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Data     []byte `json:"data"`
			MIMEType string `json:"mimeType"`
		}
		if json.Unmarshal(block, &c) != nil {
			return mcp.Result{Bytes: a.bytes}, errors.New("the tool's result is not valid")
		}
		switch c.Type {
		case "text", "image", "audio":
			out.Content = append(out.Content, mcp.Content{Type: c.Type, Text: c.Text, Data: c.Data, MIMEType: c.MIMEType})
		default:
			// Resources and links to them, as JSON.
			out.Content = append(out.Content, mcp.Content{Type: "text", Text: string(block)})
		}
	}
	switch {
	case w.Structured.Kind() == '{':
		out.Structured = w.Structured
	case len(w.Structured) > 0 && w.Structured.Kind() != 'n' && len(out.Content) == 0:
		out.Content = append(out.Content, mcp.Content{Type: "text", Text: string(w.Structured)})
	}
	return out, nil
}
