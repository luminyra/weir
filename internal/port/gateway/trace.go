package gateway

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/obs/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/domain/usage"
)

// Instrumentation names weir's tracer and meter.
const Instrumentation = "github.com/luminyra/weir"

// The span attributes weir sets. Those of the OpenTelemetry GenAI
// conventions describe the inference each attempt asks of a provider;
// weir's own describe routing.
const (
	attrOperation      = attribute.Key("gen_ai.operation.name")
	attrProvider       = attribute.Key("gen_ai.provider.name")
	attrRequestModel   = attribute.Key("gen_ai.request.model")
	attrRequestStream  = attribute.Key("gen_ai.request.stream")
	attrMaxTokens      = attribute.Key("gen_ai.request.max_tokens")
	attrInputTokens    = attribute.Key("gen_ai.usage.input_tokens")
	attrOutputTokens   = attribute.Key("gen_ai.usage.output_tokens")
	attrCacheRead      = attribute.Key("gen_ai.usage.cache_read.input_tokens")
	attrCacheWrite     = attribute.Key("gen_ai.usage.cache_write.input_tokens")
	attrReasoning      = attribute.Key("gen_ai.usage.reasoning.output_tokens")
	attrAudioSeconds   = attribute.Key("weir.audio.seconds")
	attrAudioTokens    = attribute.Key("weir.audio.tokens")
	attrImages         = attribute.Key("weir.images")
	attrImageTokens    = attribute.Key("weir.images.tokens")
	attrCharacters     = attribute.Key("weir.audio.characters")
	attrFirstChunk     = attribute.Key("gen_ai.response.time_to_first_chunk")
	attrServerAddress  = attribute.Key("server.address")
	attrServerPort     = attribute.Key("server.port")
	attrErrorType      = attribute.Key("error.type")
	attrRoute          = attribute.Key("weir.route")
	attrClientAPI      = attribute.Key("weir.client_api")
	attrRequestID      = attribute.Key("weir.request_id")
	attrAppID          = attribute.Key("weir.application_id")
	attrMember         = attribute.Key("weir.member")
	attrKeyID          = attribute.Key("weir.key_id")
	attrSession        = attribute.Key("weir.session")
	attrCandidates     = attribute.Key("weir.candidates")
	attrAttempts       = attribute.Key("weir.attempts")
	attrErrorKind      = attribute.Key("weir.error_kind")
	attrCost           = attribute.Key("weir.cost_usd")
	attrWeirProvider   = attribute.Key("weir.provider")
	attrCredential     = attribute.Key("weir.credential")
	attrAttempt        = attribute.Key("weir.attempt")
	attrUpstreamAPI    = attribute.Key("weir.upstream_api")
	attrOutcome        = attribute.Key("weir.outcome")
	attrCooldown       = attribute.Key("weir.cooldown")
	attrCooldownFor    = attribute.Key("weir.cooldown_seconds")
	attrDisabled       = attribute.Key("weir.disabled")
	attrBudgetEstimate = attribute.Key("weir.budget.estimate_usd")
	attrRewriteRules   = attribute.Key("weir.rewrite.rules")
	attrBreakpoints    = attribute.Key("weir.cache.auto_breakpoints")
)

// The outcomes of an attempt, its weir.outcome: success, failover when
// another target or credential may take the request, failed when none
// may, and canceled when the client went away.
const (
	outcomeSuccess  = "success"
	outcomeFailover = "failover"
	outcomeFailed   = "failed"
	outcomeCanceled = "canceled"
)

// tracerOf returns the gateway's tracer, which records nothing without a
// provider.
func tracerOf(tp trace.TracerProvider) trace.Tracer {
	if tp == nil {
		tp = noop.NewTracerProvider()
	}
	return tp.Tracer(Instrumentation)
}

// route names the route of a model API for the server span and its
// metrics: the pattern, without the Gemini model the path carries.
func route(pattern string, h http.HandlerFunc) http.HandlerFunc {
	_, path, _ := strings.Cut(pattern, " ")
	return func(w http.ResponseWriter, r *http.Request) {
		telemetry.SetHTTPRoute(r, path)
		h(w, r)
	}
}

// operation is the GenAI operation of a client API.
func operation(clientAPI string) string {
	switch clientAPI {
	case upstream.DialectGemini:
		return "generate_content"
	case routing.KindEmbedding:
		return "embeddings"
	case routing.KindRerank:
		return "rerank"
	case transcriptionsAPI.name, translationsAPI.name, speechAPI.name, decisionsAPI.name, imageGeneration, imageEdit:
		return clientAPI
	}
	return "chat"
}

// startRequest starts the span of a gateway request, a child of the
// server span, and sets the trace ID that the usage record keeps in it and
// in the header of the answer: it is the client's only when the client
// sent a valid one.
func (g *Gateway) startRequest(ctx context.Context, h http.Header, rec *usage.Record) (context.Context, trace.Span) {
	ctx, span := g.tracer.Start(ctx, "gateway", trace.WithAttributes(
		attrOperation.String(operation(rec.ClientDialect)),
		attrClientAPI.String(rec.ClientDialect),
		attrRequestID.String(rec.RequestID),
	))
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		rec.TraceID = sc.TraceID().String()
		h.Set("X-Weir-Trace-Id", rec.TraceID)
	}
	if rec.Session != "" {
		span.SetAttributes(attrSession.String(rec.Session))
	}
	return ctx, span
}

// resolved names the request's span after the route it asked for, once
// that route exists.
func resolved(span trace.Span, route string, candidates int) {
	span.SetName("gateway " + route)
	span.SetAttributes(attrRoute.String(route), attrRequestModel.String(route), attrCandidates.Int(candidates))
}

// endRequest records how a request ended on its span. Only a failure of
// weir or of every provider, a 5xx, is a span error: a 4xx is the
// client's.
func endRequest(span trace.Span, rec *usage.Record, p *Principal) {
	defer span.End()
	if !span.IsRecording() {
		return
	}
	attrs := []attribute.KeyValue{attrAttempts.Int(rec.Attempts)}
	if p != nil {
		attrs = append(attrs, attrMember.String(p.Member.Name), attrKeyID.String(p.Key.ID), attrAppID.String(p.Key.ApplicationID.String()))
	}
	if rec.Stream {
		attrs = append(attrs, attrRequestStream.Bool(true))
	}
	if rec.Cost > 0 {
		attrs = append(attrs, attrCost.Float64(float64(rec.Cost)/1e9))
	}
	if rec.ErrorKind != "" {
		attrs = append(attrs, attrErrorKind.String(rec.ErrorKind))
	}
	if rec.Status >= 500 {
		kind := rec.ErrorKind
		if kind == "" {
			kind = strconv.Itoa(rec.Status)
		}
		attrs = append(attrs, attrErrorType.String(kind))
		span.SetStatus(codes.Error, kind)
	}
	span.SetAttributes(attrs...)
}

// skipped records on a request's span a target it could not try.
func skipped(span trace.Span, c inference.Candidate, reason string) {
	span.AddEvent("target skipped", trace.WithAttributes(attrWeirProvider.String(c.Up.Name),
		attrRequestModel.String(c.Target.Model), attribute.String("weir.reason", reason)))
}

// attempt is the span of one upstream attempt.
type attempt struct{ span trace.Span }

// startAttempt starts the span of the nth attempt, a GenAI client span
// named after the operation and the upstream model.
func (g *Gateway) startAttempt(ctx context.Context, op string, c inference.Candidate, n int, stream bool) (context.Context, *attempt) {
	attrs := []attribute.KeyValue{
		attrOperation.String(op),
		attrProvider.String(providerName(c.Up.Preset, c.Endpoint.Platform, c.Endpoint.Dialect)),
		attrRequestModel.String(c.Target.Model),
		attrWeirProvider.String(c.Up.Name),
		attrUpstreamAPI.String(c.Endpoint.Dialect),
		attrAttempt.Int(n),
	}
	if label := c.Label(); label != "" {
		attrs = append(attrs, attrCredential.String(label))
	}
	if stream {
		attrs = append(attrs, attrRequestStream.Bool(true))
	}
	if host, port, ok := serverOf(c.Endpoint.Base); ok {
		attrs = append(attrs, attrServerAddress.String(host), attrServerPort.Int(port))
	}
	ctx, span := g.tracer.Start(ctx, op+" "+c.Target.Model, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
	return ctx, &attempt{span: span}
}

// fail ends the attempt as a failure of kind, an error of the upstream's.
func (a *attempt) fail(outcome, kind string) {
	a.span.SetAttributes(attrOutcome.String(outcome), attrErrorType.String(kind))
	a.span.SetStatus(codes.Error, kind)
	a.span.End()
}

// canceled ends the attempt of a client that went away, no error of the
// upstream's.
func (a *attempt) canceled() {
	a.span.SetAttributes(attrOutcome.String(outcomeCanceled))
	a.span.End()
}

// succeed ends the attempt that answered, with the request's usage, once
// its response has reached the client.
func (a *attempt) succeed(rec *usage.Record) {
	attrs := []attribute.KeyValue{attrOutcome.String(outcomeSuccess),
		attrInputTokens.Int64(rec.InputTokens + rec.CacheReadTokens + rec.CacheWrite5m + rec.CacheWrite1h),
		attrOutputTokens.Int64(rec.OutputTokens)}
	if rec.CacheReadTokens > 0 {
		attrs = append(attrs, attrCacheRead.Int64(rec.CacheReadTokens))
	}
	if w := rec.CacheWrite5m + rec.CacheWrite1h; w > 0 {
		attrs = append(attrs, attrCacheWrite.Int64(w))
	}
	if rec.ReasoningTokens > 0 {
		attrs = append(attrs, attrReasoning.Int64(rec.ReasoningTokens))
	}
	if rec.AudioSeconds > 0 {
		attrs = append(attrs, attrAudioSeconds.Int64(rec.AudioSeconds))
	}
	if n := rec.AudioInputTokens + rec.AudioOutputTokens; n > 0 {
		attrs = append(attrs, attrAudioTokens.Int64(n))
	}
	if rec.OutputImages > 0 {
		attrs = append(attrs, attrImages.Int64(rec.OutputImages))
	}
	if n := rec.ImageInputTokens + rec.ImageOutputTokens; n > 0 {
		attrs = append(attrs, attrImageTokens.Int64(n))
	}
	if rec.Characters > 0 {
		attrs = append(attrs, attrCharacters.Int64(rec.Characters))
	}
	a.span.SetAttributes(attrs...)
	switch {
	case rec.Status == 499:
		a.span.SetAttributes(attrOutcome.String(outcomeCanceled))
	case rec.ErrorKind != "":
		// The upstream broke off or sent what cannot be read.
		a.span.SetAttributes(attrErrorType.String(rec.ErrorKind))
		a.span.SetStatus(codes.Error, rec.ErrorKind)
	}
	a.span.End()
}

// firstChunk records when the first chunk of a stream reached the client:
// on the request's span as the time since the request began, and as an
// event of the attempt that streamed it.
func firstChunk(request, attempt trace.Span, start, first time.Time) {
	request.SetAttributes(attrFirstChunk.Float64(first.Sub(start).Seconds()))
	attempt.AddEvent("first chunk", trace.WithTimestamp(first))
}

// note records on the span in ctx, an attempt's, what an upstream answer
// did to the target or credential: a cooldown or a disable.
func note(ctx context.Context, attrs ...attribute.KeyValue) {
	trace.SpanFromContext(ctx).SetAttributes(attrs...)
}

// cooldownAttrs describe a cooldown on an attempt's span.
func cooldownAttrs(reason string, d time.Duration) []attribute.KeyValue {
	return []attribute.KeyValue{attrCooldown.String(reason), attrCooldownFor.Float64(d.Seconds())}
}

// providerName is the gen_ai.provider.name of a provider: the
// convention's name of a known vendor or cloud platform, else the
// preset's ID, else the dialect an endpoint speaks.
func providerName(preset, platform, dialect string) string {
	switch platform {
	case upstream.PlatformVertex:
		return "gcp.vertex_ai"
	case upstream.PlatformBedrock:
		return "aws.bedrock"
	case upstream.PlatformAzure:
		return "azure.ai.openai"
	}
	switch preset {
	case "gemini":
		return "gcp.gemini"
	case "moonshot":
		return "moonshot_ai"
	case "xai":
		return "x_ai"
	case "", "openai-compatible", "anthropic-compatible":
		if dialect == upstream.DialectResponses {
			return upstream.DialectOpenAI
		}
		return dialect
	}
	return preset
}

// serverOf returns the host and port of a base URL.
func serverOf(base string) (string, int, bool) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return "", 0, false
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		switch u.Scheme {
		case "http":
			port = 80
		default:
			port = 443
		}
	}
	return u.Hostname(), port, true
}

// rewrote notes on an attempt's span how its request was rewritten.
func rewrote(span trace.Span, rw rewritten) {
	if rw.rules > 0 {
		span.SetAttributes(attrRewriteRules.Int(rw.rules))
	}
	if rw.breakpoints > 0 {
		span.SetAttributes(attrBreakpoints.Int(rw.breakpoints))
	}
}
