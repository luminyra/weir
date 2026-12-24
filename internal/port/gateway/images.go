package gateway

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/lane"
	"github.com/luminyra/toll"
	"go.opentelemetry.io/otel/trace"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate"
)

// The client APIs of image requests in the usage record.
const (
	imageGeneration = "image_generation"
	imageEdit       = "image_edit"
)

const (
	imageInputTokens  = inference.ImageInputTokens
	imageOutputTokens = inference.ImageOutputTokens
)

const (
	// maxImageFiles are the files an edit may upload: OpenAI's 16 images
	// and a mask.
	maxImageFiles = 17
	// The tokens a budget hold assumes: for an image in the prompt, and
	// for a generated one, whose size gives them when the request names
	// it, at pixelsPerToken; both are above what OpenAI documents for its
	// high quality.
	holdImageInput   = 6500
	holdImageOutput  = 16384
	pixelsPerToken   = 128
	maxHoldImages    = 1000
	defaultArkSeries = 15
)

// image serves POST /v1/images/generations and, with edit, POST
// /v1/images/edits, whose body is a multipart form or JSON. Requests are
// routed like a generation and passed through to OpenAI-compatible
// providers, with the images, or the stream of image events, as they
// send them.
func (g *Gateway) image(edit bool) http.HandlerFunc {
	api := audioAPI{imageGeneration, routing.KindImage, upstream.OpImage}
	if edit {
		api = audioAPI{imageEdit, routing.KindImage, upstream.OpImageEditJSON}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		api, begin := api, time.Now()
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

		var up *upload
		var req imageRequest
		var body []byte
		var fields map[string]jsontext.Value
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if edit && media == "multipart/form-data" {
			api.op = upstream.OpImageEdit
			var err error
			if up, err = readUpload(w, r, g.o.MaxBodyBytes, maxImageFiles); err != nil {
				if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
					rec.Status = g.fail(w, d, translate.KindTooLarge, http.StatusRequestEntityTooLarge, "request body too large", 0)
				} else {
					rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest,
						"the request is not a multipart form with images: "+truncate(err.Error(), 200), 0)
				}
				return
			}
			defer up.Close()
			req = formImageRequest(up)
		} else {
			var status int
			if body, status = g.readBody(w, r, d); status != 0 {
				rec.Status = status
				return
			}
			if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
				rec.Status = g.fail(w, d, translate.KindInvalidRequest, http.StatusBadRequest, "the request body is not a JSON object", 0)
				return
			}
			req = jsonImageRequest(fields)
		}
		rec.Route, rec.Stream = req.model, req.stream
		if !g.nameEndUser(w, r, d, call, func() string {
			if up != nil {
				return openAIEndUser(up.value)
			}
			return fieldsEndUser(fields)
		}) {
			return
		}
		span := trace.SpanFromContext(ctx)
		adm, ok := g.admitRoute(ctx, w, r, d, call, span, req.model, api.kind, upstream.DialectOpenAI, api.op, &metricRoute)
		if !ok {
			return
		}
		policies, ok := g.contentPolicies(w, d, adm.st, call.Caller, adm.rt, rec)
		if !ok {
			return
		}
		switch {
		case policies == nil:
		case up != nil:
			if !policies.checkFields(ctx, w, d, up.fields) {
				return
			}
		default:
			if body, ok = policies.checkBody(ctx, w, d, body); !ok {
				return
			}
			fields = nil
			_ = json.Unmarshal(body, &fields) // checked above
		}
		hold := req.hold()
		x := &exchange{g: g, w: w, r: r, span: span, call: call, st: adm.st, route: adm.rt, start: rec.CreatedAt, begin: begin, model: req.model,
			dialect: d, raw: true, op: api.op, opName: operation(api.name), stream: req.stream,
			cands: adm.cands, strategy: adm.rt.Strategy, seed: g.sticky(adm.rt, call.Caller, r, nil, false).seed,
			estimate: func(price toll.Price, found bool) toll.Amount {
				u, _ := hold.meter(price)
				return inference.EstimateUsage(price, found, u)
			},
			errorDialect: func(inference.Candidate) translate.Dialect { return errorDialect },
		}
		if req.inputs > 0 {
			x.ways = inference.Ways{{toll.OutputImages}, {toll.InputTokens, imageInputTokens, imageOutputTokens}, {toll.InputTokens, toll.Images, imageOutputTokens}}
		}
		if up != nil {
			x.body = func(cand inference.Candidate) ([]byte, error) { return up.fieldsJSON(cand.Target.Model), nil }
			x.send = func(ctx context.Context, cand inference.Candidate, rw rewritten) (*http.Request, error) {
				body, err := up.body(rw.body)
				if err != nil {
					return nil, err
				}
				return g.formRequest(ctx, r, cand, api.op, body, req.stream, rw.headers)
			}
		} else {
			x.body = func(cand inference.Candidate) ([]byte, error) { return imageBody(fields, cand) }
		}
		x.relay = func(w http.ResponseWriter, a *lane.Attempt, s *attemptState) error {
			if isEventStream(a.Response.Header) {
				events := &imageEvents{}
				lines := &eventLines{max: maxResponse, each: events.event}
				err := g.relayRaw(w, a, s, lines)
				lines.end()
				spent := events.spent(req.inputs)
				s.usage, s.image, s.estimated = spent.tokens(), &spent, err != nil
				if events.failed {
					s.errorKind = kindName(translate.KindServer)
				}
				return err
			}
			data, err := s.readResponse(a.Response.Body)
			if err != nil {
				return err
			}
			data, spent := imageAnswer(data, req)
			s.usage, s.image = spent.tokens(), &spent
			copyRawHeaders(w.Header(), a.Response.Header)
			s.status = a.Response.StatusCode
			w.WriteHeader(a.Response.StatusCode)
			_, err = w.Write(data)
			return err
		}
		x.charge = func(s *attemptState) (toll.Amount, bool) {
			var spent imageUsage
			if s.image != nil {
				spent = *s.image
			}
			rec.ImageInputTokens, rec.ImageOutputTokens = spent.imageIn, spent.imageOut
			rec.InputImages, rec.OutputImages = spent.inputs, spent.outputs
			u, partial := spent.meter(s.price)
			cost, unpriced := inference.Charge(s.price, s.found, u)
			if a := spent.author; a != (imageAuthor{}) {
				price, found, fallback := g.router.Price(a.model, s.cand.Up.Preset, x.start)
				more, missing := inference.Charge(price, found, toll.Usage{toll.InputTokens: a.in, toll.OutputTokens: a.out})
				cost, partial = cost+more, partial || missing || fallback
			}
			return cost, unpriced || partial
		}
		x.forward()
	}
}

// imageRequest is what weir reads of an image request.
type imageRequest struct {
	model, prompt, size string
	stream              bool
	// n are the images asked for, inputs the images sent.
	n, inputs int64
}

// formImageRequest reads the form of an edit.
func formImageRequest(up *upload) imageRequest {
	req := imageRequest{model: up.value("model"), prompt: up.value("prompt"), size: up.value("size"), stream: up.value("stream") == "true", n: 1}
	if n, err := strconv.ParseInt(up.value("n"), 10, 64); err == nil {
		req.n = n
	}
	for _, f := range up.files {
		if f.field != "mask" {
			req.inputs++
		}
	}
	return req
}

// jsonImageRequest reads a JSON request. Vendors take the images to edit
// as image, a string, an object or an array, or as images.
func jsonImageRequest(fields map[string]jsontext.Value) imageRequest {
	req := imageRequest{n: 1}
	for name, v := range map[string]any{"model": &req.model, "prompt": &req.prompt, "size": &req.size, "stream": &req.stream, "n": &req.n} {
		_ = json.Unmarshal(fields[name], v)
	}
	// SiliconFlow's name for n.
	var batch int64
	_ = json.Unmarshal(fields["batch_size"], &batch)
	req.n = max(req.n, batch)
	// Ark's Seedream makes a series of up to max_images when asked to.
	var series string
	if _ = json.Unmarshal(fields["sequential_image_generation"], &series); series == "auto" {
		o := struct {
			Max int64 `json:"max_images"`
		}{Max: defaultArkSeries}
		_ = json.Unmarshal(fields["sequential_image_generation_options"], &o)
		req.n = max(req.n, o.Max)
	}
	for _, name := range []string{"image", "images"} {
		switch v := fields[name]; v.Kind() {
		case '[':
			items, _ := elements(v)
			req.inputs += int64(len(items))
		case '"', '{':
			req.inputs++
		}
	}
	return req
}

// hold is what the request may use at most, for a budget reservation.
func (r imageRequest) hold() imageUsage {
	n := min(max(r.n, 1), maxHoldImages)
	each := int64(holdImageOutput)
	if w, h, ok := strings.Cut(strings.ToLower(r.size), "x"); ok {
		pw, err1 := strconv.ParseInt(w, 10, 32)
		ph, err2 := strconv.ParseInt(h, 10, 32)
		if err1 == nil && err2 == nil && pw > 0 && ph > 0 && pw <= 1<<14 && ph <= 1<<14 {
			each = max(pw*ph/pixelsPerToken, 1)
		}
	}
	return imageUsage{
		textIn: int64(len(r.prompt)/2 + 1), imageIn: r.inputs * holdImageInput, imageOut: n * each,
		inputs: r.inputs, outputs: n,
	}
}

// imageBody is a JSON image request for a target: its model replaced,
// and OpenAI's size named image_size for SiliconFlow.
func imageBody(fields map[string]jsontext.Value, cand inference.Candidate) ([]byte, error) {
	if v, ok := fields["size"]; ok && cand.Up.Preset == "siliconflow" {
		fields = maps.Clone(fields)
		if _, set := fields["image_size"]; !set {
			fields["image_size"] = v
		}
		delete(fields, "size")
	}
	return passBody(fields, cand.Target.Model, false)
}

// imageUsage is what an image request used: the tokens the provider
// counted, and the images.
type imageUsage struct {
	textIn, imageIn, textOut, imageOut int64
	// inputs are the images of the prompt, outputs the images generated.
	inputs, outputs int64
	author          imageAuthor
}

// imageAuthor is the text model that wrote an SVG after the image the
// image model made, with its tokens, which OpenAI bills at its own rates.
type imageAuthor struct {
	model   string
	in, out int64
}

// tokens are the text tokens of the usage, for the record.
func (u imageUsage) tokens() translate.Usage {
	return translate.Usage{Input: u.textIn + u.author.in, Output: u.textOut + u.author.out}
}

// meter is the usage in the meters price has rates for, since tokens and
// images measure the same pictures in two ways: image tokens when they
// have a rate, else images. Image tokens with neither go at the text
// rate, which partial reports, since vendors price them higher.
func (u imageUsage) meter(price toll.Price) (m toll.Usage, partial bool) {
	rated := func(m toll.Meter) bool { _, ok := price.Rates[m]; return ok }
	m = toll.Usage{toll.Requests: 1, toll.InputTokens: u.textIn, toll.OutputTokens: u.textOut}
	perImage := false
	switch {
	case u.imageOut > 0 && rated(imageOutputTokens):
		m[imageOutputTokens] = u.imageOut
	case rated(toll.OutputImages):
		m[toll.OutputImages] = u.outputs
		perImage = true
	case u.imageOut > 0 && rated(toll.OutputTokens):
		m[toll.OutputTokens] += u.imageOut
		partial = true
	default:
		m[toll.OutputImages] = u.outputs
	}
	switch {
	case u.imageIn > 0 && rated(imageInputTokens):
		m[imageInputTokens] = u.imageIn
	case u.inputs > 0 && rated(toll.Images):
		m[toll.Images] = u.inputs
	case u.imageIn > 0 && rated(toll.InputTokens):
		m[toll.InputTokens] += u.imageIn
		partial = true
	case u.imageIn > 0 && !perImage:
		m[imageInputTokens] = u.imageIn
	}
	if perImage {
		// A vendor that bills by the image may still count tokens.
		for _, t := range []toll.Meter{toll.InputTokens, toll.OutputTokens} {
			if !rated(t) {
				delete(m, t)
			}
		}
	}
	return m, partial
}

// wireImageUsage is the usage member of image answers and events:
// OpenAI's tokens, and the image counts of Ark and Bailian.
type wireImageUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	InputDetails struct {
		ImageTokens int64 `json:"image_tokens"`
	} `json:"input_tokens_details"`
	OutputDetails struct {
		TextTokens int64 `json:"text_tokens"`
	} `json:"output_tokens_details"`
	GeneratedImages  *int64 `json:"generated_images"`
	OutputImageCount *int64 `json:"output_image_count"`
	ImageCount       *int64 `json:"image_count"`
	InputImages      *int64 `json:"input_images"`
	InputImageCount  *int64 `json:"input_image_count"`
}

// add reads the usage into u.
func (a *wireImageUsage) add(u *imageUsage) {
	image := min(max(a.InputDetails.ImageTokens, 0), max(a.InputTokens, 0))
	u.imageIn += image
	u.textIn += max(a.InputTokens, 0) - image
	text := min(max(a.OutputDetails.TextTokens, 0), max(a.OutputTokens, 0))
	u.textOut += text
	u.imageOut += max(a.OutputTokens, 0) - text
	for _, n := range []*int64{a.GeneratedImages, a.OutputImageCount, a.ImageCount} {
		if n != nil && *n >= 0 {
			u.outputs = *n
			break
		}
	}
	for _, n := range []*int64{a.InputImages, a.InputImageCount} {
		if n != nil && *n >= 0 {
			u.inputs = *n
			break
		}
	}
}

// imageAnswer reads what an answer used: its usage, and the images of
// its data, of which Ark marks the failed ones with an error. An answer
// that names its images only "images", as SiliconFlow's, gets them as
// OpenAI's data too.
func imageAnswer(data []byte, req imageRequest) ([]byte, imageUsage) {
	u := imageUsage{inputs: req.inputs}
	type picture struct {
		Error jsontext.Value `json:"error"`
	}
	var a struct {
		Data   []picture       `json:"data"`
		Images jsontext.Value  `json:"images"`
		Usage  *wireImageUsage `json:"usage"`
		Author *struct {
			Model string `json:"model"`
			In    int64  `json:"input_tokens"`
			Out   int64  `json:"output_tokens"`
		} `json:"svg_usage"`
	}
	if json.Unmarshal(data, &a) != nil {
		// The provider answered; assume it made what was asked for.
		u.outputs = min(max(req.n, 1), maxHoldImages)
		return data, u
	}
	if a.Data == nil && a.Images.Kind() == '[' {
		var all map[string]jsontext.Value
		if json.Unmarshal(a.Images, &a.Data) == nil && json.Unmarshal(data, &all) == nil {
			all["data"] = a.Images
			if out, err := json.Marshal(all, json.Deterministic(true)); err == nil {
				data = out
			}
		}
	}
	for _, p := range a.Data {
		if k := p.Error.Kind(); k != '{' && k != '"' {
			u.outputs++
		}
	}
	if a.Usage != nil {
		a.Usage.add(&u)
	}
	if a.Author != nil {
		u.author = imageAuthor{a.Author.Model, max(a.Author.In, 0), max(a.Author.Out, 0)}
	}
	return data, u
}

// imageEvents reads the events of a stream of images: OpenAI sends one
// image_generation.completed or image_edit.completed event, with its
// usage, per image; Ark an image_generation.partial_succeeded per image
// and one image_generation.completed with the usage of them all.
type imageEvents struct {
	usage             imageUsage
	completed, series int64
	counted           bool
	failed            bool
}

func (e *imageEvents) event(line []byte) {
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return
	}
	var v struct {
		Type  string          `json:"type"`
		Usage *wireImageUsage `json:"usage"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &v) != nil {
		return
	}
	switch v.Type {
	case "image_generation.completed", "image_edit.completed":
		e.completed++
	case "image_generation.partial_succeeded":
		e.series++
	case "error":
		e.failed = true
	}
	if v.Usage != nil {
		e.counted = e.counted || v.Usage.GeneratedImages != nil
		v.Usage.add(&e.usage)
	}
}

// spent is the usage of the events read.
func (e *imageEvents) spent(inputs int64) imageUsage {
	u := e.usage
	if u.inputs == 0 {
		u.inputs = inputs
	}
	switch {
	case e.counted:
	case e.series > 0:
		u.outputs = e.series
	default:
		u.outputs = e.completed
	}
	return u
}
