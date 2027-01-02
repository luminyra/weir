package gateway

import (
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/loom"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/audio"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// DashScope's speech recognition, by the Qwen-Audio-ASR models of Bailian,
// takes an audio file in base64 within a JSON request:
// https://help.aliyun.com/zh/model-studio/qwen-audio-asr-http-api

// The largest request with audio in it, and the longest recording, that
// DashScope takes.
const (
	maxDashScopeBody  = 10 << 20
	maxDashScopeAudio = 5 * time.Minute
)

var (
	// dashScopeFormats are the audio formats DashScope documents.
	dashScopeFormats = []string{"aac", "amr", "avi", "flac", "flv", "m4a", "mkv", "mov", "mp3", "mp4", "mpeg", "ogg", "opus", "wav", "webm", "wma", "wmv"}
	// dashScopeNames are the formats of a container that several share, the
	// usual one first.
	dashScopeNames = map[audio.Format][]string{
		audio.MP4: {"m4a", "mp4", "mov"}, audio.Ogg: {"ogg", "opus"}, audio.WebM: {"webm", "mkv"},
	}
	// dashScopeMedia are the media types that are not audio/ and the format.
	dashScopeMedia = map[string]string{"m4a": "audio/mp4", "mp3": "audio/mpeg", "opus": "audio/ogg"}
	// dashScopeLanguages are the languages it takes a hint of.
	dashScopeLanguages = strings.Fields("zh en ja ko vi th id ms tl hi ar fr de es pt ru it nl sv da fi no el pl cs hu ro bg hr sk " +
		"tr fa mr ml ne ky az ka hy sl sq et lv lt ca eu gl or dv as kmr tig fy ba be tt ia mhr tok")
)

// ownTranscription reports a target that transcribes with its vendor's own
// API, DashScope's, rather than OpenAI's.
func ownTranscription(c inference.Candidate) bool {
	return c.Endpoint.Transcription == upstream.TranscribeDashScope
}

type dashScopeMessage struct {
	Role    string          `json:"role"`
	Content []dashScopePart `json:"content"`
}

type dashScopePart struct {
	Type  string          `json:"type"`
	Text  string          `json:"text,omitempty"`
	Audio *dashScopeAudio `json:"input_audio,omitempty"`
}

type dashScopeAudio struct {
	Data string `json:"data"`
}

// dashScopeRequest is DashScope's request to transcribe a file in a
// container, which may be unknown, from the text fields of OpenAI's as a
// JSON object, and the response_format they ask for. prompt goes along as
// context and language as a hint; fields without a counterpart, such as
// temperature, are left out. It fails with an errUnfit for what DashScope
// cannot do.
func dashScopeRequest(file *uploadFile, container audio.Format, fields []byte) (body []byte, answerAs string, err error) {
	obj, err := rewrite.Members(fields)
	if err != nil || obj == nil {
		return nil, "", errors.New("the form fields are not a JSON object")
	}
	field := func(name string) string {
		v, _ := obj.Get(name)
		if v.Kind() == '[' {
			items, _ := elements(v)
			if len(items) == 0 {
				return ""
			}
			v = items[len(items)-1]
		}
		if v.Kind() == 'n' {
			return ""
		}
		return fieldText(v)
	}
	invalid := func(msg string) error { return &errUnfit{translate.KindInvalidRequest, msg} }
	answerAs = field("response_format")
	switch {
	case answerAs != "" && answerAs != "json" && answerAs != "text":
		return nil, "", invalid("this model does not transcribe to response_format " + strconvQuote(truncate(answerAs, 40)) + "; use json or text")
	case field("stream") == "true":
		return nil, "", invalid("this model does not stream transcripts; leave stream out")
	}
	format := dashScopeFormat(file, container)
	if format == "" {
		return nil, "", invalid("the format of the audio file is not known; give its name an extension, one of " + strings.Join(dashScopeFormats, ", "))
	}
	tooLarge := &errUnfit{translate.KindTooLarge, "the audio file is too large for this model, which takes about 7.5 MiB at most"}
	if file.size > maxDashScopeBody/4*3 {
		return nil, "", tooLarge
	}
	media := dashScopeMedia[format]
	if media == "" {
		media = "audio/" + format
	}
	var data strings.Builder
	data.Grow(64 + base64.StdEncoding.EncodedLen(int(file.size)))
	data.WriteString("data:" + media + ";base64,")
	enc := base64.NewEncoder(base64.StdEncoding, &data)
	if _, err := io.Copy(enc, file.open()); err != nil {
		return nil, "", err
	}
	_ = enc.Close()

	var req struct {
		Model string `json:"model"`
		Input struct {
			Messages []dashScopeMessage `json:"messages"`
		} `json:"input"`
		Parameters struct {
			Format    string   `json:"format"`
			Languages []string `json:"language_hints,omitempty"`
		} `json:"parameters"`
	}
	req.Model = field("model")
	if prompt := field("prompt"); prompt != "" {
		req.Input.Messages = append(req.Input.Messages, dashScopeMessage{"user", []dashScopePart{{Type: "input_text", Text: prompt}}})
	}
	// The message with the audio goes last.
	req.Input.Messages = append(req.Input.Messages, dashScopeMessage{"user", []dashScopePart{{Type: "input_audio", Audio: &dashScopeAudio{data.String()}}}})
	req.Parameters.Format = format
	// A language it has no code for is left to it to recognize.
	language, _, _ := strings.Cut(strings.ToLower(field("language")), "-")
	if slices.Contains(dashScopeLanguages, language) {
		req.Parameters.Languages = []string{language}
	}
	if body, err = json.Marshal(req); err != nil {
		return nil, "", err
	}
	if len(body) > maxDashScopeBody {
		return nil, "", tooLarge
	}
	return body, answerAs, nil
}

// dashScopeFormat is DashScope's name for the format of a file: what its
// container is, or else what its name or content type says, or "".
func dashScopeFormat(file *uploadFile, container audio.Format) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(file.name), "."))
	if names := dashScopeNames[container]; names != nil {
		if slices.Contains(names, ext) {
			return ext
		}
		return names[0]
	}
	if container != "" {
		return string(container)
	}
	media, _, _ := strings.Cut(strings.ToLower(file.contentType), ";")
	_, sub, _ := strings.Cut(strings.TrimSpace(media), "/")
	for _, f := range []string{ext, strings.TrimPrefix(sub, "x-")} {
		if slices.Contains(dashScopeFormats, f) {
			return f
		}
	}
	return ""
}

// dashScopeAnswer turns DashScope's answer into OpenAI's in a
// response_format, json or text, with its content type and what it used.
// Some models answer at the top level and bill the seconds of audio; their
// tokens count the context, which is free. Others answer in output, and
// their tokens, when they report any, are what they bill.
func dashScopeAnswer(data []byte, answerAs string) (out []byte, contentType string, spent speechUsage, err error) {
	var a struct {
		Text   *string `json:"text"`
		Output *struct {
			Text *string `json:"text"`
		} `json:"output"`
		Usage *struct {
			Duration     float64 `json:"duration"`
			InputTokens  int64   `json:"input_tokens"`
			OutputTokens int64   `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, "", spent, err
	}
	text := a.Text
	if text == nil && a.Output != nil {
		text = a.Output.Text
	}
	if text == nil {
		if a.Usage == nil {
			return nil, "", spent, errors.New("the answer has no transcript")
		}
		text = new(string) // it heard nothing
	}
	answer := struct {
		Text  string         `json:"text"`
		Usage map[string]any `json:"usage,omitempty"`
	}{Text: *text}
	if u := a.Usage; u != nil {
		spent.seconds = max(u.Duration, 0)
		if spent.seconds > 0 {
			answer.Usage = map[string]any{"type": "duration", "seconds": spent.seconds}
		}
		if in, out := max(u.InputTokens, 0), max(u.OutputTokens, 0); a.Output != nil && in+out > 0 {
			spent.reported, spent.audioIn, spent.textOut = true, in, out
			answer.Usage = map[string]any{"type": "tokens", "input_tokens": in, "output_tokens": out, "total_tokens": in + out}
		}
	}
	if answerAs == "text" {
		return []byte(*text + "\n"), "text/plain; charset=utf-8", spent, nil
	}
	out, err = json.Marshal(answer, json.Deterministic(true))
	return out, "application/json", spent, err
}

// dashScopeError turns DashScope's error, a code and a message at the top
// level, into OpenAI's. It answers 400 to an account in arrears and to a
// file that is too large as well, which get the status that says so.
func dashScopeError(status int, body []byte) (int, []byte) {
	var e struct {
		Code      string         `json:"code"`
		Message   string         `json:"message"`
		RequestID string         `json:"request_id"`
		Error     jsontext.Value `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		e.Message = truncate(strings.TrimSpace(string(body)), 500)
	} else if e.Error.Kind() == '{' {
		return status, body
	}
	switch {
	case e.Code == "Arrearage":
		status = http.StatusPaymentRequired
	case status == http.StatusBadRequest && (e.Code == "BadRequest.TooLarge" ||
		strings.Contains(e.Message, "max bytes per data-uri item") || strings.Contains(e.Message, "file size is too large")):
		status = http.StatusRequestEntityTooLarge
	}
	if e.Message == "" {
		e.Message = http.StatusText(status)
	}
	if e.RequestID != "" {
		e.Message += " (request_id " + e.RequestID + ")"
	}
	_, out := translate.CodedError(errorDialect, loom.KindOf(status), status, e.Message, e.Code)
	return status, out
}
