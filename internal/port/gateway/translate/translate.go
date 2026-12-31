// Package translate is weir's only door to loom. Every conversion between
// the client's dialect and the upstream's goes through it, so a change in
// loom's API stays in this file.
package translate

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"

	"github.com/luminyra/loom"
	"github.com/luminyra/loom/anthropic"
	"github.com/luminyra/loom/gemini"
	"github.com/luminyra/loom/openai"
	"github.com/luminyra/loom/responses"

	"github.com/luminyra/weir/internal/domain/upstream"
)

// Dialect is a provider API format.
type Dialect = loom.Dialect

// Usage is a request's token counts, in loom's convention: the input
// buckets do not overlap and Output includes Reasoning.
type Usage = loom.Usage

// Info is what [Peek] reads from a request body.
type Info = loom.Info

// Kind classifies an error the same way for every dialect.
type Kind = loom.ErrorKind

// The error kinds weir answers with.
const (
	KindServer         = loom.ErrorServer
	KindInvalidRequest = loom.ErrorInvalidRequest
	KindAuthentication = loom.ErrorAuthentication
	KindPermission     = loom.ErrorPermission
	KindNotFound       = loom.ErrorNotFound
	KindTooLarge       = loom.ErrorTooLarge
	KindRateLimit      = loom.ErrorRateLimit
	KindOverloaded     = loom.ErrorOverloaded
)

// For returns the dialect of a name. compat selects the conventions of
// OpenAI-compatible providers for the openai dialect.
func For(name string, compat bool) Dialect {
	switch name {
	case upstream.DialectOpenAI:
		if compat {
			return openai.Compat
		}
		return openai.Dialect
	case upstream.DialectResponses:
		return responses.Dialect
	case upstream.DialectAnthropic:
		return anthropic.Dialect
	case upstream.DialectGemini:
		return gemini.Dialect
	}
	return nil
}

// Peek reads the members of a request body that routing needs.
func Peek(body []byte) (Info, error) { return loom.Peek(body) }

// Request turns a client's request body into the upstream's, naming the
// upstream model. maxTokens is the output limit for an upstream that
// requires one when the request has none. stream matters for a Gemini
// client, which asks for a stream in its URL rather than its body.
// passthrough names the vendor members the request keeps when it is
// translated to another dialect.
func Request(body []byte, from, to Dialect, model string, maxTokens int, stream bool, passthrough []string) ([]byte, error) {
	opts := loom.Options{Model: model, MaxTokens: maxTokens, Passthrough: passthrough}
	if from.Name() != upstream.DialectGemini || loom.Same(from, to) {
		return loom.TranslateRequest(body, from, to, opts)
	}
	req, err := from.DecodeRequest(body)
	if err != nil {
		return nil, err
	}
	req.Model, req.Stream = model, stream
	req.Messages = loom.PairToolCalls(req.Messages)
	return loom.EncodeRequest(req, to, opts)
}

// Response turns an upstream's response body into the client's, naming
// the model the client asked for, and returns its usage.
func Response(body []byte, from, to Dialect, clientModel string) ([]byte, Usage, error) {
	return loom.TranslateResponse(body, from, to, loom.Options{Model: clientModel})
}

// Stream copies an upstream event stream to w in the client's dialect and
// returns what it used, also when it fails part way.
func Stream(ctx context.Context, r io.Reader, from, to Dialect, w io.Writer, clientModel string, includeUsage bool) (Tally, error) {
	var t Tally
	u, err := loom.TranslateStream(ctx, r, tallied{from, &t}, to, w, loom.Options{Model: clientModel, IncludeUsage: includeUsage})
	t.Usage = u
	return t, err
}

// UpstreamError turns an upstream error response into the client's
// dialect, with the status to send.
func UpstreamError(status int, body []byte, from, to Dialect) (int, []byte) {
	return loom.TranslateError(status, body, from, to)
}

// Classify reads the kind and message of an upstream error response.
func Classify(status int, body []byte, from Dialect) (Kind, string) {
	e := from.DecodeError(status, body)
	if e == nil {
		return loom.KindOf(status), ""
	}
	return e.Kind, e.Message
}

// Error renders weir's own error in a dialect, with its status. A zero
// status uses the kind's usual one.
func Error(to Dialect, kind Kind, status int, message string) (int, []byte) {
	return CodedError(to, kind, status, message, "")
}

// CodedError renders weir's own error with a machine-readable code, in
// the dialect's place for it: OpenAI's error.code, a code member beside
// Anthropic's error.type, a google.rpc.ErrorInfo reason in Gemini.
func CodedError(to Dialect, kind Kind, status int, message, code string) (int, []byte) {
	if status == 0 {
		status = loom.StatusOf(kind)
	}
	return to.EncodeError(&loom.Error{Kind: kind, Status: status, Message: message, Code: code})
}

// IsMalformed reports a body that is not valid JSON of the expected shape.
func IsMalformed(err error) bool { return errors.Is(err, loom.ErrMalformed) }

// Answer is a whole model response in loom's form.
type Answer = loom.Response

// Decode reads a whole response body of a dialect.
func Decode(body []byte, from Dialect) (*Answer, error) { return from.DecodeResponse(body) }

// Unfinished reports a response of the Responses API that the provider has
// only accepted, to write it in the background.
func Unfinished(r *Answer) bool { return r.RawStop == "queued" || r.RawStop == "in_progress" }

// Deferred reports a body of Chat Completions with nothing but an ID to ask for
// the answer with once the provider has written it, as xAI gives for a request
// with deferred.
func Deferred(body []byte, from Dialect) bool {
	if from.Name() != upstream.DialectOpenAI {
		return false
	}
	var r struct {
		ID      string         `json:"request_id"`
		Choices jsontext.Value `json:"choices"`
		Error   jsontext.Value `json:"error"`
		Code    jsontext.Value `json:"code"`
	}
	return json.Unmarshal(body, &r) == nil && r.ID != "" && r.Choices == nil && r.Error == nil && r.Code == nil
}

// Encode renders a whole response in the client's dialect, naming the
// model the client asked for.
func Encode(r *Answer, to Dialect, clientModel string) ([]byte, error) {
	return to.EncodeResponse(r, &loom.Options{Model: clientModel})
}

// Replay writes a whole response to w as the client's event stream.
func Replay(w io.Writer, r *Answer, to Dialect, clientModel string, includeUsage bool) error {
	return loom.StreamResponse(w, r, to, loom.Options{Model: clientModel, IncludeUsage: includeUsage})
}

// Collect reads a whole event stream of a dialect into its response.
func Collect(r io.Reader, from Dialect) (*Answer, error) { return loom.CollectStream(r, from) }

// UpstreamErrorOf returns an error reported by a dialect's stream or
// answer, if err is one.
func UpstreamErrorOf(err error) (*loom.Error, bool) { return errors.AsType[*loom.Error](err) }

// RenderError renders an error in a dialect, with its status.
func RenderError(to Dialect, e *loom.Error) (int, []byte) { return to.EncodeError(e) }
