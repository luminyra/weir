package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// EndUserHeader names the end user a request is for, on every API. weir
// does not send it upstream.
const EndUserHeader = "X-Weir-End-User"

// ResourceHeader names one resource of an end user across client sessions.
// Like EndUserHeader it is private to the gateway.
const ResourceHeader = "X-Weir-Resource"

// nameEndUser records which of its users an application's request is for:
// the one [EndUserHeader] names, or else the client API's own field, which
// field reads. It answers the client when the header is no end user's ID.
//
// Only an application's own key speaks for others. What any other key
// names is ignored rather than refused: clients such as Claude Code fill
// the APIs' fields by themselves, and a member's requests are the
// member's whatever they say. For the same reason a field that does not
// hold an ID weir takes names nobody, while the header, which is meant
// for weir alone, is refused.
func (g *Gateway) nameEndUser(w http.ResponseWriter, r *http.Request, d translate.Dialect, call *inference.Call, field func() string) bool {
	if !call.Caller.Key.EndUsers {
		return true
	}
	if named := r.Header.Values(EndUserHeader); len(named) > 0 {
		if len(named) > 1 || endUserID(named[0]) == "" {
			call.Record.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest,
				EndUserHeader+" must be one ID of 1 to 128 visible ASCII characters without spaces", 0)
			return false
		}
		call.Record.EndUser = named[0]
	} else {
		call.Record.EndUser = field()
	}
	if named := r.Header.Values(ResourceHeader); len(named) > 0 {
		if len(named) != 1 || endUserID(named[0]) == "" || call.Record.EndUser == "" {
			call.Record.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest,
				ResourceHeader+" requires an end user and one resource ID of 1 to 128 visible ASCII characters without spaces", 0)
			return false
		}
		call.NameResource(named[0])
	}
	return true
}

// bodyEndUser reads the end user a generation names in its dialect's own
// field: OpenAI's safety_identifier or user, or Anthropic's
// metadata.user_id. Gemini has none.
func bodyEndUser(dialect string, body []byte) string {
	switch dialect {
	case upstream.DialectOpenAI, upstream.DialectResponses:
		var v struct {
			SafetyIdentifier jsontext.Value `json:"safety_identifier"`
			User             jsontext.Value `json:"user"`
		}
		_ = json.Unmarshal(body, &v) // peeked at before
		return fieldsEndUser(map[string]jsontext.Value{"safety_identifier": v.SafetyIdentifier, "user": v.User})
	case upstream.DialectAnthropic:
		var v struct {
			Metadata jsontext.Value `json:"metadata"`
		}
		var metadata struct {
			UserID string `json:"user_id"`
		}
		_ = json.Unmarshal(body, &v)
		_ = json.Unmarshal(v.Metadata, &metadata)
		return endUserID(metadata.UserID)
	}
	return ""
}

// fieldsEndUser is openAIEndUser of a JSON body's members.
func fieldsEndUser(fields map[string]jsontext.Value) string {
	return openAIEndUser(func(name string) string {
		var s string
		_ = json.Unmarshal(fields[name], &s)
		return s
	})
}

// openAIEndUser reads the end user from the fields of OpenAI's APIs:
// safety_identifier, or user, which it replaces and which some clients
// use to group cached prompts instead.
func openAIEndUser(value func(name string) string) string {
	for _, name := range []string{"safety_identifier", "user"} {
		if id := endUserID(value(name)); id != "" {
			return id
		}
	}
	return ""
}

// endUserID is s when it is an end user's ID that weir takes, else empty.
func endUserID(s string) string {
	if domain.ValidateEndUser("", s) != nil {
		return ""
	}
	return s
}
