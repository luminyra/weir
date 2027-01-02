package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/lane"
	"github.com/luminyra/toll"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
	"github.com/luminyra/weir/internal/port/gateway/audio"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// audioAPI is one of OpenAI's audio APIs, which weir passes through to
// the providers' OpenAI endpoints, or translates for a vendor with an API
// of its own.
type audioAPI struct {
	// name is the client API in the usage record.
	name string
	// kind is the kind of route the API serves.
	kind string
	op   upstream.Op
}

var (
	transcriptionsAPI = audioAPI{"transcription", routing.KindTranscription, upstream.OpTranscribe}
	translationsAPI   = audioAPI{"translation", routing.KindTranscription, upstream.OpTranslate}
	speechAPI         = audioAPI{"speech", routing.KindSpeech, upstream.OpSpeech}
)

// Rates of speech that budget holds assume: generous, so that a hold
// covers what a request may use.
const (
	// holdAudioTokens are the audio tokens a second of audio may take.
	holdAudioTokens = 25
	// holdTextTokens are the text tokens a second of speech may say.
	holdTextTokens = 10
	// holdCharsPerSecond is the slowest speech a hold assumes, in
	// characters a second, as slow Chinese at a quarter speed is.
	holdCharsPerSecond = 2
	// voiceBytesPerSecond is the bitrate weir assumes of a recording
	// whose duration neither the provider nor its container tells: 16
	// kbit/s, compressed voice.
	voiceBytesPerSecond = 2000
	// pcmRate is the sample rate of raw PCM speech, OpenAI's, and the
	// highest that billing takes a request's sample_rate at.
	pcmRate = 24000
	// losslessBytesPerSecond and compressedBytesPerSecond are the most a
	// recording takes a second, as 48 kHz 16-bit stereo PCM and 512 kbit/s
	// compressed audio do: an upload plays at least its size at that rate,
	// whatever its container claims.
	losslessBytesPerSecond   = 192000
	compressedBytesPerSecond = 64000
)

// beginAudio starts a request of an audio API: its record, span and
// caller. It answers the client and returns false when the key does not
// authenticate.
func (g *Gateway) beginAudio(w http.ResponseWriter, r *http.Request, api audioAPI) (*http.Request, *inference.Call, func(), bool) {
	start := g.o.now()
	reqID := requestID(r)
	w.Header().Set("X-Request-Id", reqID)
	rec := &usage.Record{
		ID: uuid.NewV7(), CreatedAt: start, RequestID: reqID, ClientDialect: api.name,
		ClientIP: clientIP(r), UserAgent: truncate(r.UserAgent(), 256), Session: session(r),
	}
	ctx, span := g.startRequest(r.Context(), w.Header(), rec)
	r = r.WithContext(ctx)
	p, ok := g.authenticate(w, r, errorDialect)
	if !ok {
		endRequest(span, rec, nil)
		return nil, nil, nil, false
	}
	return r, inference.Begin(p, rec), func() { endRequest(span, rec, p) }, true
}

// transcribe serves POST /v1/audio/transcriptions and
// /v1/audio/translations: a multipart upload of an audio file, routed
// like a generation and passed through to OpenAI-compatible providers,
// with the answer, or the stream of transcript events, as they send it.
// For Bailian it translates the request and the answer, see dashscope.go.
func (g *Gateway) transcribe(api audioAPI) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		begin := time.Now()
		r, call, end, ok := g.beginAudio(w, r, api)
		if !ok {
			return
		}
		defer end()
		ctx, rec, d := r.Context(), call.Record, errorDialect
		var metricRoute *routing.Route
		w, cut := g.hold(ctx, w, d, call)
		defer cut()
		defer func() { g.finish(ctx, call, metricRoute) }()

		up, err := readUpload(w, r, g.o.MaxBodyBytes, 1)
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				rec.Status = g.fail(w, d, translate.KindTooLarge, http.StatusRequestEntityTooLarge, "request body too large", 0)
			} else {
				rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest,
					"the request is not a multipart form with an audio file: "+truncate(err.Error(), 200), 0)
			}
			return
		}
		defer up.Close()
		model := up.value("model")
		stream := up.value("stream") == "true"
		rec.Route, rec.Stream = model, stream
		if !g.nameEndUser(w, r, d, call, func() string { return openAIEndUser(up.value) }) {
			return
		}
		span := trace.SpanFromContext(ctx)
		adm, ok := g.admitRoute(ctx, w, r, d, call, span, model, api.kind, upstream.DialectOpenAI, api.op, &metricRoute)
		if !ok {
			return
		}
		policies, ok := g.contentPolicies(w, d, adm.st, call.Caller, adm.rt, rec)
		if !ok || !policies.checkFields(ctx, w, d, up.fields) {
			return
		}
		format, length, known := uploadDuration(up.files[0])
		if !known {
			g.o.Logger.DebugContext(ctx, "audio duration unknown; estimated from its size", slog.Int64("bytes", up.files[0].size))
		}
		secs := billedSeconds(length)
		prompt := int64(len(up.value("prompt"))/4 + 1)
		hold := toll.Usage{
			toll.Requests: 1, toll.AudioSeconds: secs, toll.AudioInputTokens: secs * holdAudioTokens,
			toll.InputTokens: prompt, toll.OutputTokens: secs * holdTextTokens,
		}
		x := &exchange{g: g, w: w, r: r, span: span, call: call, st: adm.st, route: adm.rt, start: rec.CreatedAt, begin: begin, model: model,
			dialect: d, raw: true, op: api.op, opName: operation(api.name), stream: stream,
			cands: adm.cands, strategy: adm.rt.Strategy, seed: g.sticky(adm.rt, call.Caller, r, nil, false).seed,
			estimate: func(_ inference.Candidate, price toll.Price, found bool, _ demand) toll.Amount {
				return inference.EstimateUsage(price, found, hold)
			},
			errorDialect: func(inference.Candidate) translate.Dialect { return errorDialect },
		}
		if f := up.value("response_format"); !stream && f != "" && !strings.HasSuffix(f, "json") {
			// A text answer has no room for tokens, unless weir writes it.
			x.narrow = func(c inference.Candidate) bool { return !ownTranscription(c) }
		}
		var answerAs string // the response_format of a translated answer
		x.shape = func(cand inference.Candidate, body []byte) ([]byte, error) {
			if !ownTranscription(cand) {
				return body, nil
			}
			if known && length.Round(time.Second) > maxDashScopeAudio {
				return nil, &errUnfit{translate.KindTooLarge, "the recording is longer than the 5 minutes this model takes"}
			}
			var err error
			body, answerAs, err = dashScopeRequest(up.files[0], format, body)
			return body, err
		}
		x.fault = func(cand inference.Candidate, status int, body []byte) (int, []byte) {
			if !ownTranscription(cand) {
				return status, body
			}
			return dashScopeError(status, body)
		}
		x.body = func(cand inference.Candidate) ([]byte, error) { return up.fieldsJSON(cand.Target.Model), nil }
		x.send = func(ctx context.Context, cand inference.Candidate, rw rewritten) (*http.Request, error) {
			if ownTranscription(cand) {
				return g.request(ctx, r, cand, api.op, rw.body, false, rw.headers)
			}
			body, err := up.body(rw.body)
			if err != nil {
				return nil, err
			}
			return g.formRequest(ctx, r, cand, api.op, body, stream, rw.headers)
		}
		x.relay = func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
			var spent speechUsage
			if isEventStream(a.Response.Header) && !ownTranscription(s.cand) {
				events := &sseUsage{}
				err := g.relayRaw(w, a, s, &eventLines{max: maxEventLine, each: events.event})
				spent = events.usage
				s.usage, s.audio, s.estimated = spent.tokens(), &spent, !spent.reported && (err != nil || !known && spent.seconds == 0)
				return err
			}
			data, err := s.readResponse(a.Response.Body)
			if err != nil {
				return err
			}
			header := a.Response.Header
			if ownTranscription(s.cand) {
				var contentType string
				if data, contentType, spent, err = dashScopeAnswer(data, answerAs); err != nil {
					s.broke = "upstream_response"
					return err
				}
				header = http.Header{"Content-Type": {contentType}}
			} else {
				spent = transcriptionUsage(data)
			}
			s.usage, s.audio, s.estimated = spent.tokens(), &spent, !spent.reported && !known && spent.seconds == 0
			copyRawHeaders(w.Header(), header)
			s.status = a.Response.StatusCode
			w.WriteHeader(a.Response.StatusCode)
			_, err = w.Write(data)
			return err
		}
		x.charge = func(s *attemptState) (toll.Amount, bool) {
			spent := speechUsage{}
			if s.audio != nil {
				spent = *s.audio
			}
			if spent.seconds == 0 {
				spent.seconds = length.Seconds()
			}
			rec.AudioSeconds = billedSeconds(time.Duration(spent.seconds * float64(time.Second)))
			rec.AudioInputTokens = spent.audioIn
			if spent.reported {
				cost, unpriced := inference.Charge(s.price, s.found, spent.meter())
				if by, missing := audioCharge(s.price, s.found, toll.Usage{toll.Requests: 1, toll.AudioSeconds: rec.AudioSeconds}, toll.AudioSeconds); unpriced && !missing {
					return by, false // the price is by the second
				}
				return cost, unpriced
			}
			return audioCharge(s.price, s.found, toll.Usage{toll.Requests: 1, toll.AudioSeconds: rec.AudioSeconds}, toll.AudioSeconds)
		}
		x.forward()
	}
}

// speech serves POST /v1/audio/speech: a JSON request for text to be
// spoken, routed like a generation and passed through to
// OpenAI-compatible providers, with the audio streamed back as they
// send it.
func (g *Gateway) speech(w http.ResponseWriter, r *http.Request) {
	begin := time.Now()
	r, call, end, ok := g.beginAudio(w, r, speechAPI)
	if !ok {
		return
	}
	defer end()
	ctx, rec, d := r.Context(), call.Record, errorDialect
	var metricRoute *routing.Route
	w, cut := g.hold(ctx, w, d, call)
	defer cut()
	defer func() { g.finish(ctx, call, metricRoute) }()

	body, status := g.readBody(w, r, d)
	if status != 0 {
		rec.Status = status
		return
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(body, &fields); err != nil {
		rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request body is not a JSON object", 0)
		return
	}
	var model, input, format, streamFormat string
	var sampleRate int
	_ = json.Unmarshal(fields["model"], &model)
	_ = json.Unmarshal(fields["input"], &input)
	_ = json.Unmarshal(fields["response_format"], &format)
	_ = json.Unmarshal(fields["stream_format"], &streamFormat)
	_ = json.Unmarshal(fields["sample_rate"], &sampleRate)
	rec.Route, rec.Stream = model, streamFormat == "sse"
	if !g.nameEndUser(w, r, d, call, func() string { return fieldsEndUser(fields) }) {
		return
	}
	span := trace.SpanFromContext(ctx)
	adm, ok := g.admitRoute(ctx, w, r, d, call, span, model, speechAPI.kind, upstream.DialectOpenAI, speechAPI.op, &metricRoute)
	if !ok {
		return
	}
	policies, ok := g.contentPolicies(w, d, adm.st, call.Caller, adm.rt, rec)
	if !ok {
		return
	}
	if policies != nil {
		if body, ok = policies.checkBody(ctx, w, d, body); !ok {
			return
		}
		fields = nil
		_ = json.Unmarshal(body, &fields) // checked above
		_ = json.Unmarshal(fields["input"], &input)
	}
	chars := int64(utf8.RuneCountInString(input))
	rec.Characters = chars
	holdSeconds := chars/holdCharsPerSecond + 1
	hold := toll.Usage{
		toll.Requests: 1, toll.InputCharacters: chars, toll.InputTokens: int64(estimateTokens(body)),
		toll.Seconds: holdSeconds, toll.AudioOutputTokens: holdSeconds * holdAudioTokens,
	}
	x := &exchange{g: g, w: w, r: r, span: span, call: call, st: adm.st, route: adm.rt, start: rec.CreatedAt, begin: begin, model: model,
		dialect: d, raw: true, op: speechAPI.op, opName: operation(speechAPI.name), stream: rec.Stream,
		cands: adm.cands, strategy: adm.rt.Strategy, seed: g.sticky(adm.rt, call.Caller, r, nil, false).seed,
		estimate: func(_ inference.Candidate, price toll.Price, found bool, _ demand) toll.Amount {
			return inference.EstimateUsage(price, found, hold)
		},
		errorDialect: func(inference.Candidate) translate.Dialect { return errorDialect },
	}
	if !rec.Stream {
		x.narrow = func(inference.Candidate) bool { return true } // bare audio has no room for tokens
	}
	x.body = func(cand inference.Candidate) ([]byte, error) {
		return passBody(fields, cand.Target.Model, false)
	}
	x.relay = func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
		var spent speechUsage
		var err error
		switch {
		case isEventStream(a.Response.Header):
			events := &sseUsage{}
			err = g.relayRaw(w, a, s, &eventLines{max: maxEventLine, each: events.event})
			spent = events.usage
		case format == "pcm" || strings.HasPrefix(a.Response.Header.Get("Content-Type"), "audio/pcm"):
			var n counter
			err = g.relayRaw(w, a, s, &n)
			spent.seconds = audio.PCM(int64(n), billedPCMRate(sampleRate), 1).Seconds()
		default:
			m := newMeasure()
			err = g.relayRaw(w, a, s, m)
			spent.seconds = m.wait(err).Seconds()
		}
		s.usage, s.audio, s.estimated = spent.tokens(), &spent, err != nil && !spent.reported
		return err
	}
	x.charge = func(s *attemptState) (toll.Amount, bool) {
		spent := speechUsage{}
		if s.audio != nil {
			spent = *s.audio
		}
		rec.AudioOutputTokens = spent.audioOut
		rec.AudioSeconds = billedSeconds(time.Duration(spent.seconds * float64(time.Second)))
		u := toll.Usage{toll.Requests: 1, toll.InputCharacters: chars}
		if rec.AudioSeconds > 0 {
			u[toll.Seconds] = rec.AudioSeconds
		}
		cost, unpriced := audioCharge(s.price, s.found, u, toll.InputCharacters, toll.Seconds)
		if spent.reported {
			if byToken, missing := inference.Charge(s.price, s.found, spent.meter()); !missing || unpriced {
				return byToken, missing
			}
		}
		return cost, unpriced
	}
	x.forward()
}

// billedPCMRate is the sample rate raw PCM speech is billed at: OpenAI's
// 24 kHz 16-bit mono, or a lower sample_rate the request asks for. A
// higher one, which the client controls, would make the same bytes bill
// as shorter audio, so it bills at 24 kHz.
func billedPCMRate(requested int) int {
	if requested <= 0 || requested > pcmRate {
		return pcmRate
	}
	return requested
}

// uploadDuration names an upload's container, empty when it is unknown,
// and measures how long it plays, or estimates it from its size at
// voiceBytesPerSecond. Since the client writes the container, a measured
// duration is at least what the upload's size plays at the highest bitrate
// of its kind (see leastDuration).
func uploadDuration(up *uploadFile) (audio.Format, time.Duration, bool) {
	f, d, err := audio.Duration(up.open())
	if err == nil {
		return f, max(d, leastDuration(f, up.size)), true
	}
	return f, time.Duration(up.size) * time.Second / voiceBytesPerSecond, false
}

// leastDuration is the shortest that size bytes of a format can play: at
// 48 kHz 16-bit stereo for WAV and FLAC, at 512 kbit/s for compressed
// formats. A forged header, such as a WAV byte rate or an MP4 duration,
// cannot bill an upload for less.
func leastDuration(f audio.Format, size int64) time.Duration {
	rate := int64(compressedBytesPerSecond)
	if f == audio.WAV || f == audio.FLAC {
		rate = losslessBytesPerSecond
	}
	return time.Duration(size) * time.Second / time.Duration(rate)
}

// billedSeconds rounds a duration to the nearest second, as OpenAI bills
// audio, and to at least one second when there is any.
func billedSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return max(int64(math.Round(d.Seconds())), 1)
}

// speechUsage is what a provider reported an audio request used.
type speechUsage struct {
	// reported says that the provider counted tokens.
	reported bool
	// textIn and audioIn are the input tokens, textOut and audioOut the
	// output tokens.
	textIn, audioIn, textOut, audioOut int64
	// seconds is the duration of the audio, reported or measured.
	seconds float64
}

// tokens are the text tokens of the usage, for the record.
func (u speechUsage) tokens() translate.Usage {
	return translate.Usage{Input: u.textIn, Output: u.textOut}
}

// meter is the usage in toll's meters when the provider counted tokens.
func (u speechUsage) meter() toll.Usage {
	return toll.Usage{
		toll.Requests: 1, toll.InputTokens: u.textIn, toll.AudioInputTokens: u.audioIn,
		toll.OutputTokens: u.textOut, toll.AudioOutputTokens: u.audioOut,
	}
}

// audioCharge charges usage whose meters measure the same audio in
// different ways, such as the characters spoken and the seconds of
// speech: one without a rate makes the request unpriced only when no
// meter of the group has one.
func audioCharge(price toll.Price, found bool, u toll.Usage, group ...toll.Meter) (toll.Amount, bool) {
	cost, unpriced := inference.Charge(price, found, u)
	if !unpriced || !found {
		return cost, unpriced
	}
	b, err := price.Charge(u, "")
	if err != nil {
		return cost, true
	}
	covered := false
	for _, l := range b.Lines {
		for _, m := range group {
			covered = covered || l.Meter == m
		}
	}
	for _, m := range b.Unpriced {
		inGroup := false
		for _, gm := range group {
			inGroup = inGroup || m == gm
		}
		if m != toll.Requests && (!inGroup || !covered) {
			return cost, true
		}
	}
	return cost, false
}

// apiUsage is the usage member of OpenAI's audio answers and events:
// tokens for the GPT models, or seconds of audio for Whisper.
type apiUsage struct {
	Type              string   `json:"type"`
	Seconds           *float64 `json:"seconds"`
	InputTokens       *int64   `json:"input_tokens"`
	OutputTokens      int64    `json:"output_tokens"`
	InputTokenDetails struct {
		TextTokens  *int64 `json:"text_tokens"`
		AudioTokens *int64 `json:"audio_tokens"`
	} `json:"input_token_details"`
}

// add reads a usage member into u. Speech reports its input as text and
// its output as audio; transcription its input as audio, or as the text
// and audio of its details, and its output as text.
func (a *apiUsage) add(u *speechUsage, speech bool) {
	if a.Seconds != nil && *a.Seconds > 0 {
		u.seconds = *a.Seconds
	}
	if a.InputTokens == nil {
		return
	}
	u.reported = true
	in := *a.InputTokens
	switch {
	case speech:
		u.textIn, u.audioOut = in, a.OutputTokens
	case a.InputTokenDetails.AudioTokens != nil:
		u.audioIn = *a.InputTokenDetails.AudioTokens
		u.textIn = max(in-u.audioIn, 0)
		u.textOut = a.OutputTokens
	default:
		u.audioIn, u.textOut = in, a.OutputTokens
	}
}

// transcriptionUsage reads the usage of a transcription answer: a JSON
// answer's usage, or verbose_json's duration. Text, SRT and VTT answers
// have none.
func transcriptionUsage(data []byte) speechUsage {
	var u speechUsage
	if len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		return u
	}
	var a struct {
		Duration *float64  `json:"duration"`
		Usage    *apiUsage `json:"usage"`
	}
	if json.Unmarshal(data, &a) != nil {
		return u
	}
	if a.Duration != nil && *a.Duration > 0 {
		u.seconds = *a.Duration
	}
	if a.Usage != nil {
		a.Usage.add(&u, false)
	}
	return u
}

// sseUsage reads the usage of a stream's done event as it is relayed:
// transcript.text.done of a transcription, speech.audio.done of speech.
type sseUsage struct {
	usage speechUsage
}

// maxEventLine bounds the lines of an audio stream weir reads; longer
// ones, such as audio deltas, are passed over.
const maxEventLine = 64 << 10

// eventLines splits a stream of server-sent events written to it into
// lines and gives each to each, passing over lines longer than max.
type eventLines struct {
	max  int
	each func(line []byte)
	line []byte
	skip bool
}

func (s *eventLines) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !s.skip {
			if len(s.line)+len(chunk) > s.max {
				s.skip, s.line = true, s.line[:0]
			} else {
				s.line = append(s.line, chunk...)
			}
		}
		if i < 0 {
			break
		}
		if !s.skip {
			s.each(bytes.TrimRight(s.line, "\r"))
		}
		s.line, s.skip, p = s.line[:0], false, p[i+1:]
	}
	return n, nil
}

// end gives each a last line the stream did not end with a newline.
func (s *eventLines) end() {
	if len(s.line) > 0 && !s.skip {
		s.each(bytes.TrimRight(s.line, "\r"))
	}
	s.line = nil
}

// event reads a data line of a done event.
func (s *sseUsage) event(line []byte) {
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok || !bytes.Contains(data, []byte(`"usage"`)) {
		return
	}
	var e struct {
		Type  string    `json:"type"`
		Usage *apiUsage `json:"usage"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &e) != nil || e.Usage == nil {
		return
	}
	e.Usage.add(&s.usage, strings.HasPrefix(e.Type, "speech."))
}

// counter counts the bytes written to it.
type counter int64

func (c *counter) Write(p []byte) (int, error) {
	*c += counter(len(p))
	return len(p), nil
}

// measure measures the duration of the audio written to it as it goes,
// reading it in another goroutine.
type measure struct {
	pw   *io.PipeWriter
	done chan time.Duration
}

func newMeasure() *measure {
	pr, pw := io.Pipe()
	m := &measure{pw: pw, done: make(chan time.Duration, 1)}
	go func() {
		_, d, _ := audio.Duration(pr)
		_ = pr.Close()
		m.done <- d
	}()
	return m
}

func (m *measure) Write(p []byte) (int, error) {
	// The reader drains to the end, so a write returns; once it has
	// failed, the audio is no longer measured.
	_, _ = m.pw.Write(p)
	return len(p), nil
}

// wait ends the audio, with the relay's error, and returns its duration,
// zero when unknown.
func (m *measure) wait(err error) time.Duration {
	_ = m.pw.CloseWithError(err)
	return <-m.done
}

// relayRaw writes an accepted response of a passthrough API to the client as
// it comes, flushing each read, and passes what it relays to observe.
func (g *Gateway) relayRaw(w http.ResponseWriter, a *lane.Attempt, s *attemptState, observe io.Writer) error {
	res := a.Response
	h := w.Header()
	copyRawHeaders(h, res.Header)
	if isEventStream(res.Header) {
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
	}
	w.WriteHeader(res.StatusCode)
	s.status = res.StatusCode
	out := newStreamWriter(w, g.o.StreamIdleTimeout)
	buf := make([]byte, 32<<10)
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			_, _ = observe.Write(buf[:n])
			if _, werr := out.Write(buf[:n]); werr != nil {
				s.broke = "stream"
				return werr
			}
			_ = out.Flush()
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			s.broke = "stream"
			return err
		}
	}
}

// copyRawHeaders copies the headers of an answer that say what it is.
func copyRawHeaders(dst, src http.Header) {
	for _, k := range []string{"Content-Type", "Content-Disposition", "Content-Language"} {
		if v := src.Get(k); v != "" {
			dst.Set(k, v)
		}
	}
}

func isEventStream(h http.Header) bool {
	return strings.HasPrefix(strings.ToLower(h.Get("Content-Type")), "text/event-stream")
}

// formRequest builds the upstream request of an operation that sends a
// multipart form.
func (g *Gateway) formRequest(ctx context.Context, client *http.Request, c inference.Candidate, op upstream.Op, body *formBody, stream bool, extra []rewrite.Header) (*http.Request, error) {
	u := g.o.Wire.URL(c.Endpoint, op, c.Target.Model, false)
	if u == "" {
		return nil, errors.New("the endpoint cannot do this operation")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, body.reader())
	if err != nil {
		return nil, err
	}
	req.ContentLength = body.size()
	req.GetBody = func() (io.ReadCloser, error) { return body.reader(), nil }
	g.headers(req, client, c, stream)
	req.Header.Set("Content-Type", body.contentType)
	if !stream {
		req.Header.Set("Accept", "*/*")
	}
	setHeaders(req.Header, extra)
	if err := g.authorize(ctx, req, c, nil); err != nil {
		return nil, err
	}
	return req, nil
}
