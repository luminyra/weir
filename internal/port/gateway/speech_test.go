package gateway

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/audio"
)

// wav is a silent 16 kHz mono WAV file that plays for d.
func wav(d time.Duration) []byte {
	samples := int(d.Seconds() * 16000)
	b := make([]byte, 44+2*samples)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+2*samples))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(2*samples))
	for i := 44; i < len(b); i++ {
		b[i] = byte(i) // not silence, so a corrupted copy shows
	}
	return b
}

// form is a multipart request body: fields as name, value pairs, then a
// file when file is not nil.
func form(file []byte, fields ...string) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if file != nil {
		fw, _ := mw.CreateFormFile("file", "clip.wav")
		_, _ = fw.Write(file)
	}
	for i := 0; i+1 < len(fields); i += 2 {
		_ = mw.WriteField(fields[i], fields[i+1])
	}
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

func (e *env) upload(path, contentType string, body []byte) response {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+e.key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	r := response{status: resp.StatusCode, header: resp.Header, body: string(data)}
	_ = json.Unmarshal(data, &r.json)
	return r
}

// received is what a transcription upstream got.
type received struct {
	path   string
	fields map[string][]string
	file   []byte
	ctype  string
}

// parseForm reads a multipart request an upstream got.
func parseForm(t *testing.T, r *http.Request, body []byte) received {
	t.Helper()
	got := received{fields: map[string][]string{}}
	if r.URL != nil {
		got.path = r.URL.Path
	}
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Errorf("content type %q: %v", r.Header.Get("Content-Type"), err)
		return got
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		data, _ := io.ReadAll(p)
		if p.FileName() != "" {
			got.file, got.ctype = data, p.Header.Get("Content-Type")
			continue
		}
		got.fields[p.FormName()] = append(got.fields[p.FormName()], string(data))
	}
	return got
}

// audioUpstream answers transcriptions like Whisper and speech with a
// WAV file of a second.
func audioUpstream(t *testing.T, seen *received) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/audio/transcriptions"), strings.HasSuffix(r.URL.Path, "/audio/translations"):
			*seen = parseForm(t, r, body)
			writeBody(w, 200, `{"text":"hello","usage":{"type":"duration","seconds":3}}`)
		case strings.HasSuffix(r.URL.Path, "/audio/speech"):
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wav(time.Second))
		default:
			writeBody(w, 404, `{"error":{"message":"not found"}}`)
		}
	}
}

func whisperPrice() *toll.Price {
	return &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.AudioSeconds: toll.PerMinute(6 * toll.Milli)}}
}

func TestTranscription(t *testing.T) {
	var seen received
	up := newFake(t, nil)
	up.setHandler(audioUpstream(t, &seen))
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("stt", routing.KindTranscription, target("a", "whisper-1", 0, 0)),
		newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0)),
	})
	e.prices.SetModels([]routing.Model{{Name: "whisper-1", Price: whisperPrice()}})
	clip := wav(2 * time.Second)
	ct, body := form(clip, "model", "stt", "language", "zh", "timestamp_granularities[]", "word", "timestamp_granularities[]", "segment", "prompt", "names")
	r := e.upload("/v1/audio/transcriptions", ct, body)
	if r.status != 200 || dig(r.json, "text") != "hello" {
		t.Fatalf("transcription: %d %s", r.status, r.body)
	}
	if seen.path != "/v1/audio/transcriptions" || !bytes.Equal(seen.file, clip) || seen.ctype != "application/octet-stream" ||
		seen.fields["model"][0] != "whisper-1" || seen.fields["language"][0] != "zh" || len(seen.fields["timestamp_granularities[]"]) != 2 {
		t.Errorf("upstream got %s %v %d bytes", seen.path, seen.fields, len(seen.file))
	}
	rec := e.rec.last(t)
	// The provider's three seconds, not the two measured, are charged.
	if rec.ClientDialect != "transcription" || rec.Route != "stt" || rec.AudioSeconds != 3 || rec.Cost != 300_000 || rec.Unpriced || rec.UpstreamDialect != "openai" {
		t.Errorf("record %+v", rec)
	}

	// Translations go to their own path.
	ct, body = form(clip, "model", "stt")
	if r := e.upload("/v1/audio/translations", ct, body); r.status != 200 || seen.path != "/v1/audio/translations" || e.rec.last(t).ClientDialect != "translation" {
		t.Errorf("translation: %d %s %s", r.status, r.body, seen.path)
	}

	// An answer without usage, such as text, is charged what the file plays.
	up.setHandler(func(w http.ResponseWriter, r *http.Request, body []byte) {
		seen = parseForm(t, r, body)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "hello\n")
	})
	ct, body = form(clip, "model", "stt", "response_format", "text")
	r = e.upload("/v1/audio/transcriptions", ct, body)
	if r.status != 200 || r.body != "hello\n" || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
		t.Fatalf("text: %d %q %v", r.status, r.body, r.header)
	}
	if rec := e.rec.last(t); rec.AudioSeconds != 2 || rec.Cost != 200_000 {
		t.Errorf("measured record %+v", rec)
	}

	// Kinds do not mix, and bad forms are refused.
	ct, body = form(clip, "model", "m")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 404 {
		t.Errorf("chat route: %d %s", r.status, r.body)
	}
	noFileCT, noFile := form(nil, "model", "stt")
	noModelCT, noModel := form(clip)
	twoCT, two := twoFiles(clip)
	for _, c := range []struct {
		name, ct string
		body     []byte
	}{
		{"json", "application/json", []byte(`{"model":"stt"}`)},
		{"no file", noFileCT, noFile},
		{"no model", noModelCT, noModel},
		{"broken", "multipart/form-data; boundary=x", []byte("--x\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nb")},
		{"two files", twoCT, two},
	} {
		if r := e.upload("/v1/audio/transcriptions", c.ct, c.body); r.status != 400 || dig(r.json, "error", "message") == nil {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
	}
	if r := e.post("/v1/audio/speech", `{"model":"stt","input":"hi"}`); r.status != 404 {
		t.Errorf("transcription route on speech: %d %s", r.status, r.body)
	}
}

func twoFiles(clip []byte) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for range 2 {
		fw, _ := mw.CreateFormFile("file", "a.wav")
		_, _ = fw.Write(clip)
	}
	_ = mw.WriteField("model", "stt")
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

func TestTranscriptionFailoverAndSpool(t *testing.T) {
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 503, `{"error":{"message":"busy"}}`)
	})
	var seen received
	good := newFake(t, nil)
	good.setHandler(func(w http.ResponseWriter, r *http.Request, body []byte) {
		seen = parseForm(t, r, body)
		// gpt-4o-transcribe counts tokens.
		writeBody(w, 200, `{"text":"hi","usage":{"type":"tokens","input_tokens":120,"input_token_details":{"text_tokens":20,"audio_tokens":100},"output_tokens":7,"total_tokens":127}}`)
	})
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai", map[string]string{"openai": bad.srv.URL + "/v1"}),
		newProvider("b", "openai", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{kindRoute("stt", routing.KindTranscription, target("a", "t1", 1, 0), target("b", "gpt-4o-transcribe", 0, 0))})
	e.prices.SetModels([]routing.Model{{Name: "gpt-4o-transcribe", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{
		toll.InputTokens: 2_500_000, toll.AudioInputTokens: 6 * toll.DollarPerMillion, toll.OutputTokens: 10 * toll.DollarPerMillion,
	}}}})
	clip := wav(40 * time.Second) // 1.28 MB, past what stays in memory
	ct, body := form(clip, "model", "stt")
	r := e.upload("/v1/audio/transcriptions", ct, body)
	if r.status != 200 || !bytes.Equal(seen.file, clip) || seen.fields["model"][0] != "gpt-4o-transcribe" {
		t.Fatalf("failover: %d %s, %d bytes", r.status, r.body, len(seen.file))
	}
	rec := e.rec.last(t)
	if rec.Provider != "b" || rec.Attempts != 2 || rec.InputTokens != 20 || rec.AudioInputTokens != 100 || rec.OutputTokens != 7 ||
		rec.AudioSeconds != 40 || rec.Cost != 20*2500+100*6000+7*10000 || rec.Unpriced {
		t.Errorf("record %+v", rec)
	}
	// Without its tokens the model is unpriced, unless it has a rate per second.
	good.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"text":"hi"}`) })
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || !e.rec.last(t).Unpriced {
		t.Errorf("no usage: %d %+v", r.status, e.rec.last(t))
	}
	// The last upstream error goes back as it came when no one answers.
	good.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 400, `{"error":{"message":"Audio file might be corrupted","type":"invalid_request_error"}}`)
	})
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 400 || dig(r.json, "error", "message") == nil {
		t.Errorf("upstream error: %d %s", r.status, r.body)
	}
}

func TestTranscriptionStream(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		writeSSE(w,
			`data: {"type":"transcript.text.delta","delta":"hel"}`,
			`data: {"type":"transcript.text.delta","delta":"lo"}`,
			`data: {"type":"transcript.text.done","text":"hello","usage":{"type":"tokens","input_tokens":50,"input_token_details":{"text_tokens":0,"audio_tokens":50},"output_tokens":3,"total_tokens":53}}`)
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{kindRoute("stt", routing.KindTranscription, target("a", "gpt-4o-mini-transcribe", 0, 0))})
	ct, body := form(wav(time.Second), "model", "stt", "stream", "true")
	r := e.upload("/v1/audio/transcriptions", ct, body)
	if r.status != 200 || !strings.Contains(r.body, "transcript.text.done") || r.header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s %v", r.status, r.body, r.header)
	}
	if req, _ := up.request(); req.Header.Get("Accept") != "text/event-stream" {
		t.Errorf("accept %q", req.Header.Get("Accept"))
	}
	rec := e.rec.last(t)
	if !rec.Stream || rec.AudioInputTokens != 50 || rec.OutputTokens != 3 || rec.InputTokens != 0 || rec.AudioSeconds != 1 || rec.TTFTMillis < 0 {
		t.Errorf("record %+v", rec)
	}
}

func TestSpeech(t *testing.T) {
	var seen received
	up := newFake(t, nil)
	up.setHandler(audioUpstream(t, &seen))
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("tts", routing.KindSpeech, target("a", "tts-1", 0, 0)),
		kindRoute("mini", routing.KindSpeech, target("a", "gpt-4o-mini-tts", 0, 0)),
	})
	e.prices.SetModels([]routing.Model{
		{Name: "tts-1", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputCharacters: 15 * toll.DollarPerMillion}}},
		{Name: "gpt-4o-mini-tts", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 600_000, toll.AudioOutputTokens: 12 * toll.DollarPerMillion}}},
	})
	r := e.post("/v1/audio/speech", `{"model":"tts","input":"你好，世界","voice":"alloy","response_format":"wav"}`)
	if r.status != 200 || r.header.Get("Content-Type") != "audio/wav" || r.body != string(wav(time.Second)) {
		t.Fatalf("speech: %d %v %d bytes", r.status, r.header, len(r.body))
	}
	req, sent := up.request()
	if req.URL.Path != "/v1/audio/speech" || sent["model"] != "tts-1" || sent["voice"] != "alloy" || req.Header.Get("Accept") != "*/*" {
		t.Errorf("upstream got %s %v %v", req.URL.Path, sent, req.Header)
	}
	rec := e.rec.last(t)
	// Five characters at $15 per million; the generated second has no rate but the characters do.
	if rec.ClientDialect != "speech" || rec.Characters != 5 || rec.AudioSeconds != 1 || rec.Cost != 75_000 || rec.Unpriced {
		t.Errorf("record %+v", rec)
	}

	// Raw PCM is measured by its length, 24 kHz 16-bit mono.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "audio/pcm")
		_, _ = w.Write(make([]byte, 48000*3))
	})
	if r := e.post("/v1/audio/speech", `{"model":"tts","input":"hi","voice":"alloy","response_format":"pcm"}`); r.status != 200 || e.rec.last(t).AudioSeconds != 3 {
		t.Errorf("pcm: %d %+v", r.status, e.rec.last(t))
	}
	// A huge sample_rate, which OpenAI ignores, does not shrink the
	// seconds; a lower one bills the longer audio it means.
	if r := e.post("/v1/audio/speech", `{"model":"tts","input":"hi","voice":"alloy","response_format":"pcm","sample_rate":2000000000}`); r.status != 200 || e.rec.last(t).AudioSeconds != 3 {
		t.Errorf("pcm at a forged rate: %d %+v", r.status, e.rec.last(t))
	}
	if r := e.post("/v1/audio/speech", `{"model":"tts","input":"hi","voice":"alloy","response_format":"pcm","sample_rate":8000}`); r.status != 200 || e.rec.last(t).AudioSeconds != 9 {
		t.Errorf("pcm at 8 kHz: %d %+v", r.status, e.rec.last(t))
	}

	// GPT speech in events reports its tokens.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w,
			`data: {"type":"speech.audio.delta","audio":"`+strings.Repeat("QUFB", 30000)+`"}`,
			`data: {"type":"speech.audio.done","usage":{"input_tokens":14,"output_tokens":101,"total_tokens":115}}`)
	})
	r = e.post("/v1/audio/speech", `{"model":"mini","input":"Hello there","voice":"alloy","stream_format":"sse"}`)
	if r.status != 200 || !strings.Contains(r.body, "speech.audio.done") {
		t.Fatalf("sse: %d %s", r.status, truncate(r.body, 200))
	}
	rec = e.rec.last(t)
	if !rec.Stream || rec.InputTokens != 14 || rec.AudioOutputTokens != 101 || rec.Cost != 14*600+101*12000 || rec.Unpriced {
		t.Errorf("sse record %+v", rec)
	}
	// Audio it cannot measure, from a model priced by tokens, is unpriced.
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("not really mp3"))
	})
	if r := e.post("/v1/audio/speech", `{"model":"mini","input":"Hello","voice":"alloy"}`); r.status != 200 || !e.rec.last(t).Unpriced || e.rec.last(t).AudioSeconds != 0 {
		t.Errorf("unmeasured: %d %+v", r.status, e.rec.last(t))
	}
	for body, status := range map[string]int{`[1]`: 400, `{"input":"x"}`: 400, `{"model":"nope","input":"x"}`: 404} {
		if r := e.post("/v1/audio/speech", body); r.status != status {
			t.Errorf("%s: %d %s", body, r.status, r.body)
		}
	}
}

func TestSpeechFailover(t *testing.T) {
	// The first provider accepts, then breaks before a byte of audio.
	broken := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	var seen received
	good := newFake(t, nil)
	good.setHandler(audioUpstream(t, &seen))
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai", map[string]string{"openai": broken.srv.URL + "/v1"}),
		newProvider("b", "siliconflow", map[string]string{"openai": good.srv.URL + "/v1"}),
	}, []routing.Route{kindRoute("tts", routing.KindSpeech, target("a", "tts-1", 1, 0), target("b", "FunAudioLLM/CosyVoice2-0.5B", 0, 0))})
	r := e.post("/v1/audio/speech", `{"model":"tts","input":"hello","voice":"alloy"}`)
	if r.status != 200 || r.body != string(wav(time.Second)) {
		t.Fatalf("failover: %d %d bytes", r.status, len(r.body))
	}
	if rec := e.rec.last(t); rec.Provider != "b" || rec.Attempts != 2 || rec.AudioSeconds != 1 || !rec.Unpriced {
		t.Errorf("record %+v", rec)
	}
}

func TestSpeechBudget(t *testing.T) {
	var seen received
	up := newFake(t, nil)
	up.setHandler(audioUpstream(t, &seen))
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tracker.Close() })
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("stt", routing.KindTranscription, target("a", "whisper-1", 0, 0)),
		kindRoute("tts", routing.KindSpeech, target("a", "tts-1", 0, 0)),
	}, func(o *Options) { o.Budget = tracker })
	e.prices.SetModels([]routing.Model{
		{Name: "whisper-1", Price: whisperPrice()},
		{Name: "tts-1", Price: &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputCharacters: 15 * toll.DollarPerMillion}}},
	})
	subject := spend.Subject(spend.SubjectMember, e.member.ID.String())
	e.setBudget(spend.Budget{Subject: subject, Limits: []spend.Limit{{Window: "day", Max: toll.Cent}}})
	e.apply()
	ct, body := form(wav(2*time.Second), "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 {
		t.Fatalf("first: %d %s", r.status, r.body)
	}
	spent, err := tracker.Spent(context.Background(), subject, budget.Day)
	if err != nil || spent.Spent != 300_000 || spent.Reserved != 0 {
		t.Errorf("spent %+v %v", spent, err)
	}
	// Two minutes reserve $0.012, more than is left.
	ct, body = form(wav(2*time.Minute), "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 429 || e.rec.last(t).ErrorKind != "budget" {
		t.Errorf("over budget: %d %s", r.status, r.body)
	}
	if r := e.post("/v1/audio/speech", `{"model":"tts","input":"`+strings.Repeat("字", 1000)+`","voice":"alloy"}`); r.status != 429 {
		t.Errorf("speech over budget: %d %s", r.status, r.body)
	}
	if r := e.post("/v1/audio/speech", `{"model":"tts","input":"hi","voice":"alloy"}`); r.status != 200 {
		t.Errorf("speech: %d %s", r.status, r.body)
	}
}

func TestUploadLimits(t *testing.T) {
	var seen received
	up := newFake(t, nil)
	up.setHandler(audioUpstream(t, &seen))
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{kindRoute("stt", routing.KindTranscription, target("a", "whisper-1", 0, 0))},
		func(o *Options) { o.MaxBodyBytes = 64 << 10 })
	ct, body := form(wav(5*time.Second), "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 413 {
		t.Errorf("too large: %d %s", r.status, r.body)
	}
	ct, body = form(wav(time.Second), "model", "stt", "prompt", strings.Repeat("x", 2<<20))
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 413 {
		t.Errorf("large field: %d %s", r.status, r.body)
	}
}

func TestUploadFields(t *testing.T) {
	u := &upload{fields: []formField{{"model", "a"}, {"include[]", "logprobs"}, {"include[]", "x"}, {"temperature", "0"}}, files: []*uploadFile{{field: "file", name: `a"b.wav`, mem: []byte("RIFF"), size: 4}}}
	got := string(u.fieldsJSON("b"))
	if got != `{"model":"b","include[]":["logprobs","x"],"temperature":"0"}` {
		t.Fatalf("fields %s", got)
	}
	b, err := u.body([]byte(`{"model":"b","include[]":["logprobs",1],"temperature":0.5,"drop":null,"chunking_strategy":{"type":"auto"}}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(b.reader())
	if int64(len(data)) != b.size() {
		t.Errorf("size %d, read %d", b.size(), len(data))
	}
	r := &http.Request{Header: http.Header{"Content-Type": {b.contentType}}}
	got2 := parseForm(t, r, data)
	if got2.fields["temperature"][0] != "0.5" || len(got2.fields["include[]"]) != 2 || got2.fields["include[]"][1] != "1" ||
		got2.fields["chunking_strategy"][0] != `{"type":"auto"}` || got2.fields["drop"] != nil || string(got2.file) != "RIFF" {
		t.Errorf("form %+v", got2)
	}
	if _, err := u.body([]byte(`[1]`)); err == nil {
		t.Error("an array became a form")
	}
	if _, err := u.body([]byte(`{"a":[1,}`)); err == nil {
		t.Error("bad JSON became a form")
	}
}

func TestSpeechUsageParsing(t *testing.T) {
	for data, want := range map[string]speechUsage{
		`{"text":"x","duration":12.5}`:                                              {seconds: 12.5},
		`{"text":"x","usage":{"type":"duration","seconds":4}}`:                      {seconds: 4},
		`{"text":"x","usage":{"type":"tokens","input_tokens":9,"output_tokens":2}}`: {reported: true, audioIn: 9, textOut: 2},
		"hello":                     {},
		`{"text":`:                  {},
		"1\n00:00:00,000 --> x\nhi": {},
	} {
		if got := transcriptionUsage([]byte(data)); got != want {
			t.Errorf("%s: %+v, want %+v", data, got, want)
		}
	}
	s := &sseUsage{}
	lines := &eventLines{max: maxEventLine, each: s.event}
	stream := "event: x\r\ndata: {\"type\":\"transcript.text.delta\"}\r\n\r\n" + "data: " + strings.Repeat("A", maxEventLine+10) + "\n\n" +
		`data: {"type":"transcript.text.done","usage":{"input_tokens":5,"output_tokens":1}}` + "\n\n"
	for i := 0; i < len(stream); i += 7 {
		_, _ = lines.Write([]byte(stream[i:min(i+7, len(stream))]))
	}
	if s.usage != (speechUsage{reported: true, audioIn: 5, textOut: 1}) {
		t.Errorf("sse usage %+v", s.usage)
	}
	if billedSeconds(0) != 0 || billedSeconds(300*time.Millisecond) != 1 || billedSeconds(2500*time.Millisecond) != 3 || billedSeconds(2400*time.Millisecond) != 2 {
		t.Error("billed seconds")
	}
	// Characters and seconds measure the same speech.
	chars := toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputCharacters: 1}}
	if _, unpriced := audioCharge(chars, true, toll.Usage{toll.InputCharacters: 5, toll.Seconds: 2, "other": 1}, toll.InputCharacters, toll.Seconds); !unpriced {
		t.Error("a meter outside the group is unpriced")
	}
	if _, unpriced := audioCharge(toll.Price{}, false, toll.Usage{toll.InputCharacters: 5}, toll.InputCharacters); !unpriced {
		t.Error("no price")
	}
	if _, d, _ := audio.Duration(bytes.NewReader(wav(time.Second))); d != time.Second {
		t.Errorf("wav helper %v", d)
	}
}

func TestProbeAudio(t *testing.T) {
	var seen received
	up := newFake(t, nil)
	up.setHandler(audioUpstream(t, &seen))
	p := newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{
		kindRoute("stt", routing.KindTranscription, target("a", "whisper-1", 0, 0)),
		kindRoute("tts", routing.KindSpeech, target("a", "tts-1", 0, 0)),
	})
	res, err := e.gw.Probe(t.Context(), p, "", "", "whisper-1", nil)
	if err != nil || len(res) != 1 || !res[0].OK || !strings.HasSuffix(res[0].URL, "/audio/transcriptions") || !strings.Contains(res[0].Output, "hello") {
		t.Fatalf("transcription probe: %+v %v", res, err)
	}
	if seen.fields["model"][0] != "whisper-1" || len(seen.file) != 44+16000 {
		t.Errorf("probe upload %v %d", seen.fields, len(seen.file))
	}
	res, err = e.gw.Probe(t.Context(), p, "", "", "tts-1", nil)
	if err != nil || len(res) != 1 || !res[0].OK || !strings.HasSuffix(res[0].URL, "/audio/speech") {
		t.Fatalf("speech probe: %+v %v", res, err)
	}
	pr := e.gw.NewProber(ProberOptions{})
	up2, _ := e.gw.State().Upstream("a")
	for model, kind := range map[string]string{"whisper-1": routing.KindTranscription, "tts-1": routing.KindSpeech} {
		if err := pr.probeTarget(t.Context(), up2, model, kind, nil); err != nil {
			t.Errorf("probe %s target: %v", kind, err)
		}
	}
}

// A forged container cannot bill an upload for less than its size plays.
func TestTranscriptionForgedDuration(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"text":"x"}`) })
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{kindRoute("stt", routing.KindTranscription, target("a", "whisper-1", 0, 0))})
	// Ten seconds of 16 kHz mono WAV, a real recording, bills ten seconds.
	clip := wav(10 * time.Second)
	ct, body := form(clip, "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || e.rec.last(t).AudioSeconds != 10 {
		t.Errorf("real wav: %d %+v", r.status, e.rec.last(t))
	}
	// The same file claiming a byte rate of 100 MB/s plays 3 ms by its
	// header; it bills what 320 kB plays at 192 kB/s.
	binary.LittleEndian.PutUint32(clip[28:], 100_000_000)
	ct, body = form(clip, "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || e.rec.last(t).AudioSeconds != 2 {
		t.Errorf("forged wav: %d %+v", r.status, e.rec.last(t))
	}
}

func TestTranscriptionUnmeasured(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"text":"x"}`) })
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})},
		[]routing.Route{kindRoute("stt", routing.KindTranscription, target("a", "whisper-1", 0, 0))})
	e.prices.SetModels([]routing.Model{{Name: "whisper-1", Price: whisperPrice()}})
	// 9 kB that no container explains count as 16 kbit/s voice: 4.5 s.
	ct, body := form(bytes.Repeat([]byte("?"), 9000), "model", "stt")
	if r := e.upload("/v1/audio/transcriptions", ct, body); r.status != 200 || e.rec.last(t).AudioSeconds != 5 || e.rec.last(t).CostStatus != usage.CostEstimated {
		t.Errorf("unmeasured: %d %+v", r.status, e.rec.last(t))
	}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/audio/transcriptions", bytes.NewReader(body))
	req.Header.Set("Content-Type", ct)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("no key: %d", resp.StatusCode)
	}
}
