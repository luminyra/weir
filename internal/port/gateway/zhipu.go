package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// zhipuErrorCode follows the same nested and top-level envelopes as the
// search adapter. Keep only four digits, never the vendor's message.
func zhipuErrorCode(body []byte) string {
	var v struct {
		Code  jsontext.Value `json:"code"`
		Error *struct {
			Code jsontext.Value `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	raw := v.Code
	if v.Error != nil {
		raw = v.Error.Code
	}
	code := string(raw)
	if raw.Kind() == '"' && json.Unmarshal(raw, &code) != nil {
		return ""
	}
	if len(code) != 4 || strings.Trim(code, "0123456789") != "" {
		return ""
	}
	return code
}

type zhipuFilter struct {
	Role  string `json:"role"`
	Level int    `json:"level"`
}

// Decode optional metadata separately so a malformed entry cannot erase
// the rejection or its siblings. There are only eight distinct valid pairs.
func zhipuFilters(body []byte) []zhipuFilter {
	var v struct {
		Camel jsontext.Value `json:"contentFilter"`
		Snake jsontext.Value `json:"content_filter"`
	}
	if json.Unmarshal(body, &v) != nil {
		return nil
	}
	var filters []zhipuFilter
	for _, raw := range []jsontext.Value{v.Camel, v.Snake} {
		if raw.Kind() != '[' {
			continue
		}
		dec := jsontext.NewDecoder(bytes.NewReader(raw))
		_, _ = dec.ReadToken() // opening bracket of a validated array
		for dec.PeekKind() != ']' {
			item, err := dec.ReadValue()
			if err != nil {
				break
			}
			var entry struct {
				Role  string `json:"role"`
				Level *int   `json:"level"`
			}
			if json.Unmarshal(item, &entry) != nil || (entry.Role != "user" && entry.Role != "assistant") ||
				entry.Level == nil || *entry.Level < 0 || *entry.Level > 3 {
				continue
			}
			f := zhipuFilter{entry.Role, *entry.Level}
			if !slices.Contains(filters, f) {
				filters = append(filters, f)
			}
		}
	}
	return filters
}

var logRequestID = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)

// zhipuRejection audits the original envelope once, before translation or
// redaction. Only a confirmed 1301 changes how the gateway relays the error.
func (g *Gateway) zhipuRejection(s *attemptState, status int, body []byte) bool {
	if s.cand.Up.Preset != "zhipu" {
		return false
	}
	// Avoid decoding a normal completion a second time.
	if status != http.StatusBadRequest && !bytes.Contains(body, []byte(`"code"`)) && !bytes.Contains(body, []byte(`\u`)) {
		return false
	}
	code := zhipuErrorCode(body)
	restricted := code == "1301"
	if code == "" || (!restricted && status != http.StatusBadRequest) {
		return false
	}
	// A caller can supply arbitrary text as X-Request-Id. Fall back to
	// the gateway-generated usage row ID when it is not an identifier.
	id := slog.String("request_id", s.record.RequestID)
	if !logRequestID.MatchString(s.record.RequestID) {
		id = slog.String("usage_id", s.record.ID.String())
	}
	attrs := []slog.Attr{slog.String("target", s.cand.TargetID()), id, slog.String("provider_code", code)}
	if restricted {
		if filters := zhipuFilters(body); len(filters) != 0 {
			attrs = append(attrs, slog.Any("content_filter", filters))
		}
	}
	g.o.Logger.LogAttrs(s.ctx, slog.LevelInfo, "upstream request rejected", attrs...)
	return restricted
}

func restrictedError(d translate.Dialect) (int, []byte) {
	return translate.CodedError(d, translate.KindInvalidRequest, http.StatusBadRequest, "the provider restricted this request", contentRestricted)
}

func writeRestricted(w http.ResponseWriter, s *attemptState, d translate.Dialect) error {
	status, body := restrictedError(d)
	s.status, s.errorKind = status, kindName(translate.KindInvalidRequest)
	writeJSON(w, status, body)
	return nil
}
