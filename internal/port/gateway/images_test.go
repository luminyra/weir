package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"
)

const openAIImage = `{"created":1,"data":[{"b64_json":"QUJD"}],"usage":{"input_tokens":50,"output_tokens":1000,"total_tokens":1050,"input_tokens_details":{"text_tokens":10,"image_tokens":40}}}`

func imageTokenPrice() *toll.Price {
	return &toll.Price{Rates: map[toll.Meter]toll.Rate{
		toll.InputTokens: 5 * toll.DollarPerMillion, imageInputTokens: 8 * toll.DollarPerMillion, imageOutputTokens: 30 * toll.DollarPerMillion,
	}}
}

func perImagePrice(out toll.Amount) *toll.Price {
	return &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.OutputImages: toll.PerUnit(out)}}
}

func (e *env) price(prices map[string]*toll.Price) {
	var ms []routing.Model
	for name, p := range prices {
		ms = append(ms, routing.Model{Name: name, Price: p})
	}
	e.prices.SetModels(ms)
}

func TestImageGeneration(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, openAIImage) })
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("draw", routing.KindImage, target("a", "gpt-image", 0, 0)),
		newRoute("m", routing.StrategyPriority, target("a", "up-model", 0, 0)),
	})
	e.price(map[string]*toll.Price{"gpt-image": imageTokenPrice()})
	r := e.post("/v1/images/generations", `{"model":"draw","prompt":"a cat","size":"1024x1024","background":"opaque"}`)
	if r.status != 200 || dig(r.json, "data", 0, "b64_json") != "QUJD" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	req, body := up.request()
	if req.URL.Path != "/v1/images/generations" || body["model"] != "gpt-image" || body["background"] != "opaque" || req.Header.Get("Authorization") != "Bearer sk-a" {
		t.Errorf("upstream got %s %v", req.URL.Path, body)
	}
	rec := e.rec.last(t)
	// 10 text at $5, 40 image at $8 and 1000 image at $30 a million.
	if rec.ClientDialect != "image_generation" || rec.InputTokens != 10 || rec.ImageInputTokens != 40 || rec.ImageOutputTokens != 1000 ||
		rec.OutputImages != 1 || rec.OutputTokens != 0 || rec.Cost != 50_000+320_000+30_000_000 || rec.Unpriced {
		t.Errorf("record %+v", rec)
	}

	for name, c := range map[string]struct {
		path, body string
		status     int
	}{
		"chat route":  {"/v1/images/generations", `{"model":"m","prompt":"x"}`, 404},
		"image chat":  {"/v1/chat/completions", fmt.Sprintf(chatBody, "draw"), 404},
		"no model":    {"/v1/images/generations", `{"prompt":"x"}`, 400},
		"not json":    {"/v1/images/generations", `nope`, 400},
		"null":        {"/v1/images/edits", `null`, 400},
		"edit absent": {"/v1/images/edits", `{"model":"nope","prompt":"x"}`, 404},
	} {
		if r := e.post(c.path, c.body); r.status != c.status {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := e.do("POST", "/v1/images/generations", `{}`, nil); r.status != 401 {
		t.Errorf("no key: %d", r.status)
	}
}

// imageForm is a multipart form of an image edit.
func imageForm(fields map[string]string, files ...string) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range files {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename="%s.png"`, strings.TrimRight(f, "0123456789"), f))
		h.Set("Content-Type", "image/png")
		w, _ := mw.CreatePart(h)
		_, _ = w.Write(bytes.Repeat([]byte(f+"|"), 300_000)) // past uploadMemory
	}
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

func TestImageEditForm(t *testing.T) {
	var got []string
	bad := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 503, `{"error":{"message":"busy"}}`)
	})
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if boundary(r) == "" {
			writeBody(w, 200, `{"data":[{"url":"u"}]}`)
			return
		}
		f, err := multipart.NewReader(bytes.NewReader(body), boundary(r)).ReadForm(64 << 20)
		if err != nil {
			t.Error(err)
			return
		}
		got = nil
		for _, name := range []string{"image[]", "mask"} {
			for _, h := range f.File[name] {
				got = append(got, fmt.Sprintf("%s=%s:%s:%d", name, h.Filename, h.Header.Get("Content-Type"), h.Size))
			}
		}
		got = append(got, f.Value["model"][0], f.Value["prompt"][0])
		writeBody(w, 200, openAIImage)
	})
	e := newEnv(t, []upstream.Provider{
		newProvider("a", "openai", map[string]string{"openai": bad.srv.URL + "/v1"}),
		newProvider("b", "openai", map[string]string{"openai": up.srv.URL + "/v1"}),
		newProvider("z", "zhipu", map[string]string{"openai": bad.srv.URL + "/z"}),
		newProvider("x", "xai", map[string]string{"openai": up.srv.URL + "/x"}),
	}, []routing.Route{
		kindRoute("edit", routing.KindImage, target("a", "gpt-image", 1, 0), target("b", "gpt-image", 0, 0)),
		kindRoute("gen", routing.KindImage, target("z", "cogview", 0, 0), target("x", "imagine", 0, 0)),
	})
	e.price(map[string]*toll.Price{"gpt-image": imageTokenPrice()})
	ct, body := imageForm(map[string]string{"model": "edit", "prompt": "blue"}, "image[]1", "image[]2", "mask")
	if r := e.upload("/v1/images/edits", ct, body); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	want := []string{"image[]=image[]1.png:image/png:2700000", "image[]=image[]2.png:image/png:2700000", "mask=mask.png:image/png:1500000", "gpt-image", "blue"}
	if fmt.Sprint(got) != fmt.Sprint(want) || bad.calls.Load() != 1 {
		t.Errorf("after a failover the upstream got %v, want %v", got, want)
	}
	if rec := e.rec.last(t); rec.ClientDialect != "image_edit" || rec.InputImages != 2 || rec.Attempts != 2 || rec.ImageOutputTokens != 1000 {
		t.Errorf("record %+v", rec)
	}
	// Zhipu documents no edits and xAI only JSON ones: neither is asked.
	ct, body = imageForm(map[string]string{"model": "gen", "prompt": "blue"}, "image")
	if r := e.upload("/v1/images/edits", ct, body); r.status != 400 || !strings.Contains(r.body, "multipart image edit") {
		t.Errorf("unsupported: %d %s", r.status, r.body)
	}
	if r := e.post("/v1/images/edits", `{"model":"gen","prompt":"blue","image":{"url":"https://x/y.png"}}`); r.status != 200 {
		t.Errorf("json edit: %d %s", r.status, r.body)
	}
	if req, _ := up.request(); req.URL.Path != "/x/images/edits" || e.rec.last(t).InputImages != 1 {
		t.Errorf("json edit went to %s, %+v", req.URL.Path, e.rec.last(t))
	}
	var many []string
	for i := range maxImageFiles + 1 {
		many = append(many, fmt.Sprintf("image[]%d", i))
	}
	var small bytes.Buffer
	mw := multipart.NewWriter(&small)
	for _, f := range many {
		w, _ := mw.CreateFormFile("image[]", f)
		_, _ = w.Write([]byte("x"))
	}
	_ = mw.Close()
	if r := e.upload("/v1/images/edits", mw.FormDataContentType(), small.Bytes()); r.status != 400 || !strings.Contains(r.body, "more than 17 files") {
		t.Errorf("too many: %d %s", r.status, r.body)
	}
}

// OpenAI bills the model that writes an SVG apart from the image model.
func TestImageSVGAuthor(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeBody(w, 200, `{"data":[{"b64_json":"QUJD"}],"usage":{"input_tokens":10,"output_tokens":1000},
			"svg_usage":{"model":"writer","input_tokens":2000,"output_tokens":3000,"reasoning_tokens":500,"total_tokens":5000}}`)
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("draw", routing.KindImage, target("a", "gpt-image", 0, 0))})
	const body = `{"model":"draw","prompt":"x","output_format":"svg"}`
	prices := map[string]*toll.Price{"gpt-image": imageTokenPrice()}
	e.price(prices)
	e.post("/v1/images/generations", body)
	if rec := e.rec.last(t); !rec.Unpriced || rec.Cost != 50_000+30_000_000 {
		t.Errorf("author without a price: %+v", rec)
	}
	prices["writer"] = &toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 2 * toll.DollarPerMillion, toll.OutputTokens: 10 * toll.DollarPerMillion}}
	e.price(prices)
	e.post("/v1/images/generations", body)
	if rec := e.rec.last(t); rec.Unpriced || rec.Cost != 50_000+30_000_000+4_000_000+30_000_000 || rec.InputTokens != 2010 || rec.OutputTokens != 3000 {
		t.Errorf("record %+v", rec)
	}
}

func boundary(r *http.Request) string {
	_, b, _ := strings.Cut(r.Header.Get("Content-Type"), "boundary=")
	return strings.Trim(b, `"`)
}

func TestImagePerImageVendors(t *testing.T) {
	answers := map[string]string{
		"/ark/images/generations": `{"data":[{"url":"u1"},{"error":{"code":"x","message":"no"}}],"usage":{"generated_images":1,"output_tokens":4096,"total_tokens":4096}}`,
		"/sf/images/generations":  `{"images":[{"url":"u1"},{"url":"u2"}],"timings":{"inference":1}}`,
		"/ali/images/generations": `{"data":[{"url":"u"}],"usage":{"output_image_count":1,"input_image_count":2,"output_width":1024}}`,
		"/glm/images/generations": `{"created":1,"data":[{"url":"u"}]}`,
	}
	up := newFake(t, func(w http.ResponseWriter, r *http.Request, _ []byte) { writeBody(w, 200, answers[r.URL.Path]) })
	at := func(p string) map[string]string { return map[string]string{"openai": up.srv.URL + p} }
	e := newEnv(t, []upstream.Provider{newProvider("ark", "volcengine", at("/ark")), newProvider("sf", "siliconflow", at("/sf")),
		newProvider("ali", "bailian", at("/ali")), newProvider("glm", "zhipu", at("/glm"))}, []routing.Route{
		kindRoute("ark", routing.KindImage, target("ark", "m", 0, 0)), kindRoute("sf", routing.KindImage, target("sf", "m", 0, 0)),
		kindRoute("ali", routing.KindImage, target("ali", "in", 0, 0)), kindRoute("glm", routing.KindImage, target("glm", "none", 0, 0)),
	})
	in := perImagePrice(4 * toll.Cent)
	in.Rates[toll.Images] = toll.PerUnit(toll.Cent)
	e.price(map[string]*toll.Price{"m": perImagePrice(4 * toll.Cent), "in": in})
	for _, c := range []struct {
		route    string
		in, out  int64
		cost     toll.Amount
		unpriced bool
	}{
		{"ark", 0, 1, 4 * toll.Cent, false},
		{"sf", 0, 2, 8 * toll.Cent, false},
		{"ali", 2, 1, 6 * toll.Cent, false},
		{"glm", 0, 1, 0, true},
	} {
		r := e.post("/v1/images/generations", `{"model":"`+c.route+`","prompt":"x","size":"1024x1024"}`)
		rec := e.rec.last(t)
		if r.status != 200 || dig(r.json, "data", 0, "url") == nil || rec.InputImages != c.in || rec.OutputImages != c.out || rec.Cost != c.cost || rec.Unpriced != c.unpriced {
			t.Errorf("%s: %d %s %+v", c.route, r.status, r.body, rec)
		}
		_, body := up.request()
		if (c.route == "sf") != (body["image_size"] == "1024x1024") || (c.route == "sf") == (body["size"] == "1024x1024") {
			t.Errorf("%s: size sent as %v", c.route, body)
		}
	}
}

func TestImageStream(t *testing.T) {
	big := strings.Repeat("QUJD", 100_000) // past maxEventLine
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w, "event: image_generation.partial_image\ndata: {\"type\":\"image_generation.partial_image\",\"b64_json\":\""+big+"\",\"partial_image_index\":0}",
			"event: image_generation.completed\ndata: {\"type\":\"image_generation.completed\",\"b64_json\":\""+big+"\",\"usage\":{\"input_tokens\":10,\"output_tokens\":2000}}")
	})
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("draw", routing.KindImage, target("a", "gpt-image", 0, 0))})
	e.price(map[string]*toll.Price{"gpt-image": imageTokenPrice()})
	const body = `{"model":"draw","prompt":"x","stream":true,"partial_images":1}`
	r := e.post("/v1/images/generations", body)
	if r.status != 200 || strings.Count(r.body, big) != 2 || !strings.HasPrefix(r.header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d, %d bytes", r.status, len(r.body))
	}
	if rec := e.rec.last(t); !rec.Stream || rec.OutputImages != 1 || rec.ImageOutputTokens != 2000 || rec.InputTokens != 10 || rec.Cost != 50_000+60_000_000 {
		t.Errorf("record %+v", rec)
	}
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w, `data: {"type":"image_generation.partial_succeeded","url":"u"}`, `data: {"type":"image_generation.partial_succeeded","url":"v"}`,
			`data: {"type":"image_generation.completed","usage":{"generated_images":2,"output_tokens":8192}}`)
	})
	e.post("/v1/images/generations", body)
	if rec := e.rec.last(t); rec.OutputImages != 2 || rec.ImageOutputTokens != 8192 {
		t.Errorf("series %+v", rec)
	}
	up.setHandler(func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		writeSSE(w, `data: {"type":"error","error":{"message":"no"}}`)
	})
	e.post("/v1/images/generations", body)
	if rec := e.rec.last(t); rec.ErrorKind == "" || rec.Cost != 0 {
		t.Errorf("failed stream %+v", rec)
	}
}

func TestImageBudgetAndLimits(t *testing.T) {
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, 200, `{"data":[{"url":"u"}]}`) })
	tracker, err := budget.New(&budget.MemoryStore{}, budget.Config{})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, []upstream.Provider{newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})}, []routing.Route{
		kindRoute("draw", routing.KindImage, target("a", "m", 0, 0))}, func(o *Options) { o.Budget = tracker })
	e.price(map[string]*toll.Price{"m": perImagePrice(4 * toll.Cent)})
	e.setBudget(spend.Budget{Subject: "key:" + e.keyRec.ID, Limits: []spend.Limit{{Max: 10 * toll.Cent, Window: "day"}}})
	// Three images cost more than the budget holds; one fits, and is
	// settled at what it cost.
	if r := e.post("/v1/images/generations", `{"model":"draw","prompt":"x","n":3}`); r.status != 429 || up.calls.Load() != 0 {
		t.Fatalf("over budget: %d %s", r.status, r.body)
	}
	for i, want := range []int{200, 200, 429} {
		if r := e.post("/v1/images/generations", `{"model":"draw","prompt":"x"}`); r.status != want {
			t.Errorf("request %d: %d %s", i, r.status, r.body)
		}
	}
	// Under a budget a model without a price is refused.
	e.price(map[string]*toll.Price{})
	if r := e.post("/v1/images/generations", `{"model":"draw","prompt":"x"}`); r.status == 200 {
		t.Error("unpriced model served under a budget")
	}
}

func TestImageUsageMeter(t *testing.T) {
	u := imageUsage{textIn: 10, imageIn: 20, imageOut: 30, inputs: 1, outputs: 2}
	rates := func(ms ...toll.Meter) toll.Price {
		p := toll.Price{Rates: map[toll.Meter]toll.Rate{}}
		for _, m := range ms {
			p.Rates[m] = 1
		}
		return p
	}
	for _, c := range []struct {
		name              string
		price             toll.Price
		cost              toll.Amount
		partial, unpriced bool
	}{
		{"tokens win over images", rates(toll.InputTokens, imageInputTokens, imageOutputTokens, toll.OutputImages, toll.Images), 60, false, false},
		{"per image", rates(toll.OutputImages), 2, false, false},
		{"both images", rates(toll.OutputImages, toll.Images), 3, false, false},
		{"text rates only", rates(toll.InputTokens, toll.OutputTokens), 60, true, false},
		{"nothing", rates(), 0, false, true},
	} {
		m, partial := u.meter(c.price)
		// PerUnit rates are in picodollars; count units instead.
		var units toll.Amount
		for meter, n := range m {
			if _, ok := c.price.Rates[meter]; ok {
				units += toll.Amount(n)
			}
		}
		_, unpriced := inference.Charge(c.price, true, m)
		if units != c.cost || partial != c.partial || unpriced != c.unpriced {
			t.Errorf("%s: %v units %d partial %v unpriced %v", c.name, m, units, partial, unpriced)
		}
	}
}

func TestImageRequestHold(t *testing.T) {
	for body, want := range map[string]imageUsage{
		`{}`:                                     {textIn: 1, imageOut: holdImageOutput, outputs: 1},
		`{"n":3,"size":"1024x1024"}`:             {textIn: 1, imageOut: 3 * 8192, outputs: 3},
		`{"n":-3,"size":"axb"}`:                  {textIn: 1, imageOut: holdImageOutput, outputs: 1},
		`{"n":999999999}`:                        {textIn: 1, imageOut: maxHoldImages * holdImageOutput, outputs: maxHoldImages},
		`{"batch_size":4}`:                       {textIn: 1, imageOut: 4 * holdImageOutput, outputs: 4},
		`{"images":[{},{}]}`:                     {textIn: 1, imageIn: 2 * holdImageInput, imageOut: holdImageOutput, inputs: 2, outputs: 1},
		`{"image":"data:image/png,"}`:            {textIn: 1, imageIn: holdImageInput, imageOut: holdImageOutput, inputs: 1, outputs: 1},
		`{"sequential_image_generation":"auto"}`: {textIn: 1, imageOut: 15 * holdImageOutput, outputs: 15},
		`{"sequential_image_generation":"auto","sequential_image_generation_options":{"max_images":4}}`: {textIn: 1, imageOut: 4 * holdImageOutput, outputs: 4},
	} {
		var fields map[string]jsontext.Value
		if err := json.Unmarshal([]byte(body), &fields); err != nil {
			t.Fatal(err)
		}
		if got := jsonImageRequest(fields).hold(); got != want {
			t.Errorf("%s: %+v, want %+v", body, got, want)
		}
	}
}

// A test of an image model lists models instead of paying for an image.
func TestProbeImages(t *testing.T) {
	status := 200
	up := newFake(t, func(w http.ResponseWriter, _ *http.Request, _ []byte) { writeBody(w, status, `{"data":[]}`) })
	p := newProvider("a", "openai", map[string]string{"openai": up.srv.URL + "/v1"})
	e := newEnv(t, []upstream.Provider{p}, []routing.Route{kindRoute("draw", routing.KindImage, target("a", "gpt-image", 0, 0))})
	for s, ok := range map[int]bool{200: true, 404: true, 401: false, 500: false} {
		status = s
		res, err := e.gw.Probe(t.Context(), p, "", "openai", "gpt-image", nil)
		req, _ := up.request()
		if err != nil || len(res) != 1 || res[0].OK != ok || req.Method != "GET" || req.URL.Path != "/v1/models" {
			t.Errorf("%d: %+v %v %s %s", s, res, err, req.Method, req.URL)
		}
	}
}
