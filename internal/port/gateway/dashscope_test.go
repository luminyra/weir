package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/audio"
)

const (
	dashScopePath = "/api/v1/services/aigc/multimodal-generation/generation"
	// The answers of the two models, as Bailian documents them.
	asr4Answer = `{"sentence":{"sentence_id":1,"begin_time":360,"end_time":6228,"text":"你好","words":[{"text":"你好","speaker_id":null}]},"text":"你好","usage":{"duration":6,"input_tokens":22,"output_tokens":0,"total_tokens":22}}`
	asr3Answer = `{"output":{"sentence":{"sentence_id":1,"text":"您好"},"text":"您好"},"usage":{"duration":6,"input_tokens":78,"output_tokens":31,"total_tokens":109},"request_id":"r-1"}`
	deniedBody = `{"code":"Model.AccessDenied","message":"Model access denied","request_id":"r-2"}`
)

// bailian is a provider of the preset at a fake upstream.
func bailian(name string, f *fake) upstream.Provider {
	return newProvider(name, "bailian", map[string]string{"openai": f.srv.URL + "/compatible-mode/v1"})
}

func asrRoute(targets ...routing.Target) []routing.Route {
	return []routing.Route{kindRoute("stt", routing.KindTranscription, targets...)}
}

func asrPrices() []routing.Model {
	return []routing.Model{
		{Name: "qwen-audio-4-asr", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.AudioSeconds: 30 * toll.DollarPerMillion}}},
		{Name: "qwen-audio-3.1-asr-flash", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
			toll.InputTokens: toll.DollarPerMillion, toll.AudioInputTokens: toll.DollarPerMillion, toll.OutputTokens: 3 * toll.DollarPerMillion,
		}}},
	}
}

// namedForm is a form with a file of a name.
func namedForm(name string, file []byte, fields ...string) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(file)
	for i := 0; i+1 < len(fields); i += 2 {
		_ = mw.WriteField(fields[i], fields[i+1])
	}
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

func TestDashScopeTranscription(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, asr4Answer) })
	e := newEnv(t, []upstream.Provider{bailian("b", up)}, asrRoute(target("b", "qwen-audio-4-asr", 0, 0)))
	e.prices.SetModels(asrPrices())
	clip := wav(2 * time.Second)
	ct, body := form(clip, "model", "stt", "response_format", "json", "language", "zh", "prompt", "祺元项目", "temperature", "0")
	r := e.upload("/v1/audio/transcriptions", ct, body)
	if r.status != 200 || r.body != `{"text":"你好","usage":{"seconds":6,"type":"duration"}}` || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("answer: %d %s %v", r.status, r.body, r.header)
	}
	req, sent := up.request()
	if req.URL.Path != dashScopePath || req.Header.Get("Authorization") != "Bearer sk-b" || req.Header.Get("X-DashScope-SSE") != "disable" ||
		req.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request to %s %v", req.URL.Path, req.Header)
	}
	if sent["model"] != "qwen-audio-4-asr" || dig(sent, "parameters", "format") != "wav" || dig(sent, "parameters", "language_hints", 0) != "zh" ||
		dig(sent, "input", "messages", 0, "content", 0, "text") != "祺元项目" ||
		dig(sent, "input", "messages", 1, "content", 0, "type") != "input_audio" ||
		dig(sent, "input", "messages", 1, "content", 0, "input_audio", "data") != "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(clip) {
		t.Errorf("sent %.300v", sent)
	}
	// Bailian's six seconds are charged, not the two measured, and the
	// tokens of the context are free.
	if rec := e.rec.last(t); rec.AudioSeconds != 6 || rec.Cost != 180_000 || rec.Unpriced || rec.InputTokens+rec.AudioInputTokens != 0 || rec.UpstreamModel != "qwen-audio-4-asr" {
		t.Errorf("record %+v", rec)
	}

	ct, body = form(clip, "model", "stt", "response_format", "text")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || r.body != "你好\n" || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
		t.Errorf("text: %d %q %v", r.status, r.body, r.header)
	}

	// What Bailian cannot do is refused before it is asked.
	calls := up.calls.Load()
	for _, c := range []struct {
		name, path, file string
		clip             []byte
		fields           []string
		status           int
		says             string
	}{
		{"srt", "transcriptions", "a.wav", clip, []string{"response_format", "srt"}, 400, "use json or text"},
		{"stream", "transcriptions", "a.wav", clip, []string{"stream", "true"}, 400, "stream"},
		{"format", "transcriptions", "a.bin", []byte("what is this?"), nil, 400, "extension"},
		{"large", "transcriptions", "a.mp3", make([]byte, 7<<20+900<<10), nil, 413, "7.5 MiB"},
		{"long", "transcriptions", "a.wav", slowWAV(5*time.Minute + time.Second), nil, 413, "5 minutes"},
		{"translation", "translations", "a.wav", clip, nil, 400, "serves translation requests"},
	} {
		ct, body := namedForm(c.file, c.clip, append(c.fields, "model", "stt")...)
		r := e.upload("/v1/audio/"+c.path, ct, body)
		if msg, _ := dig(r.json, "error", "message").(string); r.status != c.status || !strings.Contains(msg, c.says) {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
		if rec := e.rec.last(t); rec.Status != c.status || rec.Cost != 0 {
			t.Errorf("%s: record %+v", c.name, rec)
		}
	}
	if up.calls.Load() != calls {
		t.Error("a refused request reached Bailian")
	}
	if rec := e.rec.last(t); rec.ErrorKind == unpricedFeature {
		t.Errorf("error kind %s", rec.ErrorKind)
	}
}

// slowWAV is a WAV file of 8-bit audio at 1 kHz, small for its length.
func slowWAV(d time.Duration) []byte {
	b := wav(time.Duration(d.Seconds() / 32 * float64(time.Second)))
	b[24], b[25], b[28], b[29] = 0xE8, 3, 0xE8, 3
	b[32], b[34] = 1, 8
	return b
}

func TestDashScopeFailover(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, body []byte) {
		if bytes.Contains(body, []byte(`"qwen-audio-4-asr"`)) {
			writeBody(w, 403, deniedBody)
			return
		}
		writeBody(w, 200, asr3Answer)
	})
	e := newEnv(t, []upstream.Provider{bailian("b", up)},
		asrRoute(target("b", "qwen-audio-4-asr", 1, 0), target("b", "qwen-audio-3.1-asr-flash", 0, 0)))
	e.prices.SetModels(asrPrices())
	ct, body := form(wav(2*time.Second), "model", "stt")
	r := e.upload("/v1/audio/transcriptions", ct, body)
	if r.status != 200 || dig(r.json, "text") != "您好" || dig(r.json, "usage", "total_tokens") != 109.0 || up.calls.Load() != 2 {
		t.Fatalf("failover: %d %s, %d calls", r.status, r.body, up.calls.Load())
	}
	// This model bills its tokens.
	if rec := e.rec.last(t); rec.Attempts != 2 || rec.UpstreamModel != "qwen-audio-3.1-asr-flash" || rec.AudioSeconds != 6 ||
		rec.AudioInputTokens != 78 || rec.OutputTokens != 31 || rec.Cost != 78*1000+31*3000 || rec.Unpriced {
		t.Errorf("record %+v", rec)
	}
	// The first target cools down, and a text answer is priced by tokens too.
	ct, body = form(wav(2*time.Second), "model", "stt", "response_format", "text")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || r.body != "您好\n" || up.calls.Load() != 3 || e.rec.last(t).Unpriced {
		t.Errorf("text: %d %q, %d calls", r.status, r.body, up.calls.Load())
	}

	// A request Bailian cannot take goes to a target that can.
	var seen received
	whisper := newFake(t, nil)
	whisper.setHandler(audioUpstream(t, &seen))
	e = newEnv(t, []upstream.Provider{bailian("b", up), newProvider("o", "openai", map[string]string{"openai": whisper.srv.URL + "/v1"})},
		asrRoute(target("b", "qwen-audio-4-asr", 1, 0), target("o", "whisper-1", 0, 0)))
	ct, body = form(wav(time.Second), "model", "stt", "response_format", "verbose_json")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || seen.fields["response_format"][0] != "verbose_json" || e.rec.last(t).Provider != "o" {
		t.Errorf("verbose_json: %d %s", r.status, r.body)
	}
	if r := e.upload("/v1/audio/translations", ct, body); r.status != 200 || seen.path != "/v1/audio/translations" {
		t.Errorf("translation: %d %s", r.status, r.body)
	}
}

func TestDashScopeErrors(t *testing.T) {
	var status int
	var answer string
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, status, answer) })
	ask := func(admin bool) (response, *env) {
		e := newEnv(t, []upstream.Provider{bailian("b", up)}, asrRoute(target("b", "qwen-audio-4-asr", 0, 0)))
		if admin {
			e.key = e.admin
		}
		ct, body := form(wav(time.Second), "model", "stt")
		return e.upload("/v1/audio/transcriptions", ct, body), e
	}
	for _, c := range []struct {
		status int
		answer string
		want   int
		says   string
	}{
		{403, deniedBody, 403, "Model access denied (request_id r-2)"},
		{400, `{"code":"InvalidParameter","message":"The audio is empty"}`, 400, "The audio is empty"},
		{400, `{"code":"InvalidParameter","message":"Exceeded limit on max bytes per data-uri item : 10485760"}`, 413, "max bytes"},
		{400, `{"code":"Arrearage","message":"Access denied, please make sure your account is in good standing."}`, 402, "good standing"},
		{429, `{"code":"Throttling.RateQuota","message":"Requests rate limit exceeded"}`, 429, "rate limit"},
		{502, `<html>bad gateway</html>`, 502, "bad gateway"},
		// A success without a transcript is no answer.
		{200, `{"code":"InternalError","message":"x"}`, 500, "cannot be read"},
		{200, `not JSON`, 500, "cannot be read"},
	} {
		status, answer = c.status, c.answer
		r, e := ask(true) // an admin reads the vendor's message
		if msg, _ := dig(r.json, "error", "message").(string); r.status != c.want || !strings.Contains(msg, c.says) || e.rec.last(t).Status != c.want {
			t.Errorf("%d %s: %d %s", c.status, c.answer, r.status, r.body)
		}
	}
	// Others get the status alone.
	status, answer = 400, `{"code":"InvalidParameter","message":"secret detail"}`
	if r, _ := ask(false); r.status != 400 || dig(r.json, "error", "message") == nil || strings.Contains(r.body, "secret") {
		t.Errorf("member: %d %s", r.status, r.body)
	}
}

// Rewrite rules change OpenAI's fields, and budgets hold and settle the
// seconds of audio.
func TestDashScopeRewriteAndBudget(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, asr4Answer) })
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracker.Close() })
	routes := asrRoute(target("b", "qwen-audio-4-asr", 0, 0))
	routes[0].Rewrite = []rewrite.Rule{{Set: map[string]jsontext.Value{"response_format": jsontext.Value(`"json"`), "language": jsontext.Value(`"en"`)}}}
	e := newEnv(t, []upstream.Provider{bailian("b", up)}, routes, func(o *Options) { o.Budget = tracker })
	e.prices.SetModels(asrPrices())
	subject := spend.Subject(spend.SubjectMember, e.member.ID.String())
	e.setBudget(spend.Budget{Subject: subject, Limits: []spend.Limit{{Window: "day", Max: toll.Cent / 10}}})
	e.apply()
	ct, body := form(wav(2*time.Second), "model", "stt", "response_format", "srt")
	r := e.upload("/v1/audio/transcriptions", ct, body)
	if _, sent := up.request(); r.status != 200 || dig(r.json, "text") != "你好" || dig(sent, "parameters", "language_hints", 0) != "en" {
		t.Fatalf("rewritten: %d %s", r.status, r.body)
	}
	spent, err := tracker.Spent(context.Background(), subject, budget.Day)
	if err != nil || spent.Spent != 180_000 || spent.Reserved != 0 {
		t.Errorf("spent %+v %v", spent, err)
	}
	ct, body = form(wav(time.Minute), "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 429 || e.rec.last(t).ErrorKind != "budget" {
		t.Errorf("over budget: %d %s", r.status, r.body)
	}
}

func TestDashScopeFormat(t *testing.T) {
	for _, c := range []struct {
		name, contentType string
		container         audio.Format
		want              string
	}{
		{"audio.m4a", "audio/mp4", audio.MP4, "m4a"},
		{"clip.MP4", "", audio.MP4, "mp4"},
		{"audio.webm", "audio/webm", audio.MP4, "m4a"}, // a wrong name
		{"audio.webm", "audio/webm;codecs=opus", audio.WebM, "webm"},
		{"audio.ogg", "audio/ogg", audio.Ogg, "ogg"},
		{"voice.opus", "", audio.Ogg, "opus"},
		{"blob", "", audio.ADTS, "aac"},
		{"voice.amr", "", "", "amr"},
		{"blob", "video/x-flv", "", "flv"},
		{"blob", "application/octet-stream", "", ""},
	} {
		if got := dashScopeFormat(&uploadFile{name: c.name, contentType: c.contentType}, c.container); got != c.want {
			t.Errorf("%s %s %s: %q, want %q", c.name, c.contentType, c.container, got, c.want)
		}
	}
	// A silent recording has no text, and seconds all the same.
	if out, _, spent, err := dashScopeAnswer([]byte(`{"usage":{"duration":3}}`), ""); err != nil || spent.seconds != 3 || string(out) != `{"text":"","usage":{"seconds":3,"type":"duration"}}` {
		t.Errorf("silence: %s %+v %v", out, spent, err)
	}
}

func TestDashScopeProbe(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, asr4Answer) })
	p := bailian("b", up)
	e := newEnv(t, []upstream.Provider{p}, asrRoute(target("b", "qwen-audio-4-asr", 0, 0)))
	res, err := e.gw.Probe(t.Context(), p, "", "", "qwen-audio-4-asr", nil)
	if err != nil || len(res) != 1 || !res[0].OK || !strings.HasSuffix(res[0].URL, dashScopePath) {
		t.Fatalf("probe: %+v %v", res, err)
	}
	if _, sent := up.request(); dig(sent, "parameters", "format") != "wav" {
		t.Errorf("probe sent %.200v", sent)
	}
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 403, deniedBody) })
	res, err = e.gw.Probe(t.Context(), p, "", "", "qwen-audio-4-asr", nil)
	if err != nil || len(res) != 1 || res[0].OK || res[0].Status != 403 || res[0].Error != "Model access denied (request_id r-2)" {
		t.Errorf("denied probe: %+v %v", res, err)
	}
}
