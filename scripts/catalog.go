//go:build ignore

// Command catalog writes the built-in model presets,
// internal/adapter/catalog/presets/models.json: for each provider preset
// the curated models below, with metadata from models.dev and prices from
// LiteLLM's price list, or from models.dev where LiteLLM has none.
// Vendors that bill in yuan keep yuan prices; weir converts them at load
// with pricing.cny_per_usd.
//
//	go run scripts/catalog.go [-litellm file|url] [-modelsdev file|url] [-out file]
//
// make catalog runs it. Review the diff against each vendor's pricing page
// (the source URL of the provider) before committing it.
package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/toll"
)

// checked is the day the curated list and prices were checked against
// the vendors' pricing pages.
const checked = "2026-12-17"

type vendor struct {
	preset string
	// md is the models.dev provider; ll the prefix of LiteLLM's names.
	md, ll   string
	currency string
	source   string
	models   []pick
}

type pick struct {
	id string
	// route names the route a preset creates; empty is the model ID.
	route string
	// md and ll name the model in models.dev and LiteLLM when they differ.
	md, ll string
	// kind is the route kind where the catalogs do not tell it.
	kind string
	// only takes the price from fix alone: the catalogs do not tell image
	// tokens from text tokens, or do not list the model.
	only bool
	// free marks a model the vendor does not charge for; other models
	// whose rates are all zero stay unpriced.
	free bool
	// fix holds rates read off the vendor's pricing page where the
	// catalogs are wrong or silent, as JSON in toll's price format and the
	// vendor's currency. Its rates replace the catalogs', its tiers merge
	// into the tier with the same threshold and its service tiers replace
	// theirs.
	fix string
}

// Fixes several models share.
const (
	batchHalf     = `{"service_tiers":{"batch":{"factor":"0.5"}}}`
	voyageBatch   = `{"service_tiers":{"batch":{"factor":"0.67"}}}`
	imagePrice    = `{"rates":{"input_tokens":"5","image_input_tokens":"8","image_output_tokens":"30"}}`
	minimaxSearch = `{"rates":{"web_search_calls":"30000"}}`
)

// Vendors that price by the hour get the rate billed most hours of the
// week: DeepSeek's off-peak price, SiliconFlow's daytime one.
var vendors = []vendor{
	{preset: "anthropic", md: "anthropic", currency: "USD", source: "https://platform.claude.com/docs/en/about-claude/pricing", models: []pick{
		{id: "claude-fable-5-2", route: "claude-fable", fix: `{"service_tiers":{"fast":{"rates":{"input_tokens":"16","output_tokens":"80","cache_read_tokens":"0.4","cache_write_5m_tokens":"20","cache_write_1h_tokens":"32"}}}}`},
		{id: "claude-opus-5-5", route: "claude-opus", fix: `{"service_tiers":{"fast":{"rates":{"input_tokens":"8","output_tokens":"40","cache_read_tokens":"0.4","cache_write_5m_tokens":"10","cache_write_1h_tokens":"16"}}}}`},
		{id: "claude-sonnet-5-5", route: "claude-sonnet"},
		{id: "claude-haiku-5-5", route: "claude-haiku"},
	}},
	{preset: "openai", md: "openai", currency: "USD", source: "https://developers.openai.com/api/docs/pricing", models: []pick{
		{id: "gpt-6.3-astra", route: "gpt-astra"},
		{id: "gpt-6.2-sol", route: "gpt-sol"},
		{id: "gpt-6.1-terra", route: "gpt-terra"},
		{id: "gpt-6-luna", route: "gpt-luna"},
		{id: "gpt-image-2.6-sunburst", route: "gpt-image", kind: "image", only: true, fix: imagePrice},
		{id: "gpt-image-2.6-flare", route: "gpt-image-flare", kind: "image", only: true, fix: imagePrice},
		{id: "text-embedding-3-large"},
		{id: "text-embedding-3-small"},
	}},
	{preset: "gemini", md: "google", ll: "gemini/", currency: "USD", source: "https://aistudio.google.com/docs/pricing", models: []pick{
		{id: "gemini-4-carbon"},
		{id: "gemini-4-neon"},
		{id: "gemini-4-hydrogen"},
		{id: "gemini-3.8-flash", route: "gemini-flash"},
		{id: "gemini-3.5-flash-lite", route: "gemini-flash-lite"},
		{id: "gemini-embedding-2"},
	}},
	{preset: "xai", md: "xai", ll: "xai/", currency: "USD", source: "https://docs.grok.com/docs/pricing", models: []pick{
		{id: "grok-4.7", route: "grok", fix: `{"rates":{"web_search_calls":"5000"}}`},
		{id: "grok-4.3", fix: `{"rates":{"web_search_calls":"5000"}}`},
	}},
	{preset: "mistral", md: "mistral", ll: "mistral/", currency: "USD", source: "https://mistral.ai/pricing#api-pricing", models: []pick{
		{id: "mistral-large-latest", route: "mistral-large", fix: batchHalf},
		{id: "mistral-small-latest", route: "mistral-small", fix: batchHalf},
		{id: "ministral-8b-latest", route: "ministral-8b", fix: batchHalf},
		{id: "mistral-embed", fix: batchHalf},
	}},
	{preset: "groq", md: "groq", ll: "groq/", currency: "USD", source: "https://groq.com/pricing", models: []pick{
		{id: "openai/gpt-oss-120b", route: "gpt-oss-120b"},
		{id: "openai/gpt-oss-20b", route: "gpt-oss-20b", fix: `{"rates":{"cache_read_tokens":"0.085"}}`},
		{id: "qwen/qwen3.8-27b", route: "qwen3.8-27b"},
	}},
	{preset: "cohere", md: "cohere", currency: "USD", source: "https://cohere.com/pricing", models: []pick{
		{id: "command-a-03-2025", route: "command-a"},
		{id: "command-a-reasoning-08-2025", route: "command-a-reasoning"},
		{id: "embed-v4.0", ll: "cohere/embed-v4.0"},
		{id: "rerank-v3.5"},
	}},
	{preset: "voyage", ll: "voyage/", currency: "USD", source: "https://docs.voyageai.com/docs/pricing", models: []pick{
		{id: "voyage-4-large", fix: voyageBatch},
		{id: "voyage-4", fix: voyageBatch},
		{id: "voyage-4-lite", fix: voyageBatch},
		{id: "voyage-code-4", fix: voyageBatch},
		{id: "rerank-3", route: "voyage-rerank"},
	}},
	{preset: "jina", currency: "USD", source: "https://api.jina.ai/v1/models", models: []pick{
		{id: "jina-embeddings-v5-text-small"},
		{id: "jina-reranker-v3.5", route: "jina-reranker"},
	}},
	{preset: "deepseek", md: "deepseek", ll: "deepseek/", currency: "USD", source: "https://api-docs.deepseek.com/quick_start/pricing", models: []pick{
		{id: "deepseek-flash", fix: `{"rates":{"input_tokens":"0.15","output_tokens":"0.6","cache_read_tokens":"0.003"}}`},
		{id: "deepseek-v4-pro", fix: `{"rates":{"input_tokens":"0.66","output_tokens":"1.98","cache_read_tokens":"0.022"}}`},
	}},
	{preset: "openrouter", md: "openrouter", ll: "openrouter/", currency: "USD", source: "https://openrouter.ai/models", models: []pick{
		{id: "anthropic/claude-sonnet-5.5", route: "claude-sonnet", fix: `{"rates":{"cache_write_1h_tokens":"4","web_search_calls":"10000"}}`},
		{id: "anthropic/claude-opus-5.5", route: "claude-opus", fix: `{"rates":{"cache_write_1h_tokens":"8","web_search_calls":"10000"}}`},
		{id: "openai/gpt-6.2-sol", route: "gpt-sol", fix: `{"rates":{"web_search_calls":"10000"}}`},
		{id: "google/gemini-4-neon", route: "gemini-4-neon", fix: `{"rates":{"web_search_calls":"14000"}}`},
		{id: "deepseek/deepseek-v4.1-flash-1214", route: "deepseek-flash", fix: `{"rates":{"input_tokens":"0.034","output_tokens":"0.46","cache_read_tokens":"0.009"}}`},
		{id: "z-ai/glm-5.4", route: "glm"},
	}},
	{preset: "vertex", md: "google-vertex", ll: "vertex_ai/", currency: "USD", source: "https://cloud.google.com/vertex-ai/generative-ai/pricing", models: []pick{
		{id: "gemini-4-neon"},
		{id: "gemini-3.8-flash", route: "gemini-flash"},
	}},
	{preset: "bedrock", md: "amazon-bedrock", currency: "USD", source: "https://aws.amazon.com/bedrock/pricing/", models: []pick{
		{id: "global.anthropic.claude-opus-5-5", route: "claude-opus"},
		{id: "global.anthropic.claude-sonnet-5-5", route: "claude-sonnet"},
		{id: "global.anthropic.claude-haiku-5-5", route: "claude-haiku"},
	}},
	{preset: "azure-openai", md: "azure", ll: "azure/", currency: "USD", source: "https://azure.microsoft.com/pricing/details/azure-openai/", models: []pick{
		{id: "gpt-6.2-sol", route: "gpt-sol"},
		{id: "gpt-6.1-terra", route: "gpt-terra"},
		{id: "gpt-6-luna", route: "gpt-luna"},
	}},
	{preset: "moonshot", md: "moonshotai-cn", currency: "CNY", source: "https://platform.kimi.com/docs/pricing/chat", models: []pick{
		{id: "kimi-k3.1-pro", route: "kimi", fix: `{"rates":{"cache_write_1h_tokens":"26"},"service_tiers":{"batch":{"factor":"0.6"}}}`},
		{id: "kimi-k3.1-pro-highspeed", fix: `{"rates":{"cache_write_1h_tokens":"52"}}`},
		{id: "kimi-k3", fix: `{"rates":{"cache_write_1h_tokens":"40"},"service_tiers":{"batch":{"factor":"0.6"}}}`},
	}},
	{preset: "zhipu", md: "zhipuai", currency: "CNY", source: "https://docs.bigmodel.cn/cn/guide/start/pricing", models: []pick{
		{id: "glm-5.4", route: "glm"},
		{id: "glm-5.3-flashx"},
		{id: "glm-5.3-flash"},
		{id: "glm-5v-turbo"},
		{id: "glm-4.7-flash", free: true},
	}},
	{preset: "bailian", md: "alibaba-cn", currency: "CNY", source: "https://help.aliyun.com/zh/model-studio/model-pricing", models: []pick{
		{id: "qwen4-max", route: "qwen-max", fix: batchHalf},
		{id: "qwen3.7-plus", route: "qwen-plus", fix: `{
			"rates": {"input_tokens": "2", "output_tokens": "8", "cache_read_tokens": "0.4", "cache_write_5m_tokens": "2.5"},
			"tiers": [{"above": 256000, "rates": {"input_tokens": "6", "output_tokens": "24", "cache_read_tokens": "1.2", "cache_write_5m_tokens": "7.5"}}],
			"service_tiers": {"batch": {"factor": "0.5"}}}`},
		{id: "qwen3.8-flash", route: "qwen-flash"},
		{id: "qwen4-35b-a3b"},
		{id: "qwen-audio-4-asr", kind: "transcription", only: true, fix: `{"rates":{"audio_seconds":"200"}}`},
		{id: "qwen-audio-3.1-asr-flash", kind: "transcription", only: true, fix: `{"rates":{"input_tokens":"0.8","audio_input_tokens":"0.8","output_tokens":"2.7"}}`},
	}},
	{preset: "volcengine", md: "volcengine", currency: "CNY", source: "https://www.volcengine.com/docs/82379/1544106", models: []pick{
		{id: "doubao-seed-2-2-turbo-261215", route: "doubao-seed-turbo", fix: `{"rates":{"audio_input_tokens":"45"}}`},
		{id: "doubao-seed-2-1-pro-260915", route: "doubao-seed-pro"},
		{id: "doubao-seed-2-1-lite-260915", route: "doubao-seed-lite", fix: `{"rates":{"audio_input_tokens":"12"}}`},
		{id: "doubao-seed-2-0-mini-260428", route: "doubao-seed-mini", fix: `{"rates": {"audio_input_tokens": "3"},
			"tiers": [{"above": 32768, "rates": {"audio_input_tokens": "6"}}, {"above": 131072, "rates": {"audio_input_tokens": "12"}}]}`},
		{id: "deepseek-v4-1-flash-261214", route: "deepseek-flash"},
		{id: "kimi-k3-1-pro-261024", route: "kimi"},
		{id: "glm-5-4-261123", route: "glm"},
	}},
	{preset: "minimax", md: "minimax-cn", currency: "CNY", source: "https://platform.minimaxi.com/docs/guides/pricing", models: []pick{
		{id: "MiniMax-M4", route: "minimax", fix: minimaxSearch},
		{id: "MiniMax-M4-Highspeed", fix: minimaxSearch},
		{id: "MiniMax-M3.1-Flash", fix: minimaxSearch},
	}},
	{preset: "siliconflow", md: "siliconflow-cn", currency: "CNY", source: "https://siliconflow.cn/pricing", models: []pick{
		{id: "deepseek-ai/DeepSeek-V4-Pro", route: "deepseek-v4-pro"},
		{id: "deepseek-ai/DeepSeek-V4-Flash", route: "deepseek-v4-flash"},
		{id: "zai-org/GLM-5.3", route: "glm"},
		{id: "Qwen/Qwen3.8-27B", route: "qwen3.8-27b"},
		{id: "moonshotai/Kimi-K2.7-Code", route: "kimi-code"},
	}},
}

// The output. It mirrors presets.File in internal/adapter/catalog/presets.
type file struct {
	Checked   string     `json:"checked"`
	Providers []provider `json:"providers"`
}

type provider struct {
	Preset   string  `json:"preset"`
	Currency string  `json:"currency"`
	Source   string  `json:"source"`
	Models   []model `json:"models"`
}

type model struct {
	ID        string      `json:"id"`
	Name      string      `json:"name,omitempty"`
	Route     string      `json:"route,omitempty"`
	Kind      string      `json:"kind,omitempty"`
	Context   int         `json:"context,omitzero"`
	Output    int         `json:"output,omitzero"`
	Input     []string    `json:"input_modalities,omitempty"`
	Outputs   []string    `json:"output_modalities,omitempty"`
	Reasoning bool        `json:"reasoning,omitzero"`
	ToolCall  bool        `json:"tool_call,omitzero"`
	Price     *toll.Price `json:"price,omitempty"`
}

type mdModel struct {
	Name       string `json:"name"`
	Reasoning  bool   `json:"reasoning"`
	ToolCall   bool   `json:"tool_call"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Limit struct {
		Context float64 `json:"context"`
		Output  float64 `json:"output"`
	} `json:"limit"`
	Cost *mdCost `json:"cost"`
}

type mdCost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
	Tiers      []struct {
		mdRates
		Tier struct {
			Type string  `json:"type"`
			Size float64 `json:"size"`
		} `json:"tier"`
	} `json:"tiers"`
}

type mdRates struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cache_read"`
	CacheWrite float64 `json:"cache_write"`
}

type llModel struct {
	Mode            string   `json:"mode"`
	MaxInputTokens  float64  `json:"max_input_tokens"`
	MaxOutputTokens float64  `json:"max_output_tokens"`
	Reasoning       bool     `json:"supports_reasoning"`
	Tools           bool     `json:"supports_function_calling"`
	Vision          bool     `json:"supports_vision"`
	Modalities      []string `json:"supported_modalities"`
	Outputs         []string `json:"supported_output_modalities"`
}

func main() {
	llSrc := flag.String("litellm", "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json", "LiteLLM price list, a file or URL")
	mdSrc := flag.String("modelsdev", "https://models.dev/api.json", "models.dev catalog, a file or URL")
	out := flag.String("out", "internal/adapter/catalog/presets/models.json", "file to write")
	flag.Parse()
	log.SetFlags(0)

	llData, mdData := read(*llSrc), read(*mdSrc)
	entries, _, err := toll.ImportLiteLLM(strings.NewReader(string(llData)))
	if err != nil {
		log.Fatal(err)
	}
	prices := map[string]toll.Price{}
	for _, e := range entries {
		prices[e.Model] = e.Price
	}
	var llRaw map[string]jsontext.Value
	if err := json.Unmarshal(llData, &llRaw); err != nil {
		log.Fatal(err)
	}
	llMeta := map[string]llModel{}
	for name, raw := range llRaw {
		var m llModel
		if json.Unmarshal(raw, &m, json.RejectUnknownMembers(false)) == nil {
			llMeta[name] = m
		}
	}
	var md map[string]struct {
		Models map[string]mdModel `json:"models"`
	}
	if err := json.Unmarshal(mdData, &md, json.RejectUnknownMembers(false)); err != nil {
		log.Fatal(err)
	}

	f := file{Checked: checked}
	missing := 0
	for _, v := range vendors {
		p := provider{Preset: v.preset, Currency: v.currency, Source: v.source}
		for _, pk := range v.models {
			m := model{ID: pk.id, Route: pk.route}
			mdID := cmp(pk.md, pk.id)
			info, hasMD := md[v.md].Models[mdID]
			llName := cmp(pk.ll, v.ll+pk.id)
			ll, hasLL := llMeta[llName]
			if !hasLL {
				llName = pk.id
				ll, hasLL = llMeta[llName]
			}
			if hasMD {
				m.Name, m.Context, m.Output = info.Name, int(info.Limit.Context), int(info.Limit.Output)
				m.Input, m.Outputs = info.Modalities.Input, info.Modalities.Output
				m.Reasoning, m.ToolCall = info.Reasoning, info.ToolCall
			} else if hasLL {
				m.Context, m.Output = int(ll.MaxInputTokens), int(ll.MaxOutputTokens)
				m.Reasoning, m.ToolCall = ll.Reasoning, ll.Tools
				m.Input, m.Outputs = ll.Modalities, ll.Outputs
			}
			if hasLL {
				switch ll.Mode {
				case "embedding":
					m.Kind = "embedding"
				case "rerank":
					m.Kind = "rerank"
				}
			}
			switch {
			case v.currency == "CNY":
				if hasMD && info.Cost != nil {
					m.Price = yuan(info.Cost)
				}
			case hasLL:
				if price, ok := prices[llName]; ok {
					m.Price = &price
				}
			}
			if m.Price == nil && hasMD && info.Cost != nil && v.currency == "USD" {
				m.Price = fromModelsDev(info.Cost, 1)
			}
			if m.Price != nil && !pk.free && zero(m.Price) {
				m.Price = nil
			}
			if pk.kind != "" {
				m.Kind = pk.kind
			}
			if pk.only {
				m.Price = nil
			}
			if pk.fix != "" {
				m.Price = fix(m.Price, pk.fix)
			}
			switch {
			case v.preset == "anthropic" || strings.Contains(pk.id, "anthropic."):
				longWrite(m.Price, 2)
			case strings.Contains(pk.id, "gpt-") && !pk.only:
				longWrite(m.Price, 2.5)
			}
			if !hasMD && !hasLL && !pk.only {
				log.Printf("%s/%s: in neither catalog", v.preset, pk.id)
				missing++
			} else if m.Price == nil {
				log.Printf("%s/%s: no price", v.preset, pk.id)
			}
			p.Models = append(p.Models, m)
		}
		f.Providers = append(f.Providers, p)
	}
	data, err := json.Marshal(f, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote %s: %d providers", *out, len(f.Providers))
	if missing > 0 {
		os.Exit(1)
	}
}

// fix lays the rates of f, toll's price as JSON, over p.
func fix(p *toll.Price, f string) *toll.Price {
	var over toll.Price
	if err := json.Unmarshal([]byte(f), &over); err != nil {
		log.Fatalf("fix %s: %v", f, err)
	}
	if p == nil {
		p = &toll.Price{}
	}
	if p.Rates == nil {
		p.Rates = map[toll.Meter]toll.Rate{}
	}
	maps.Copy(p.Rates, over.Rates)
	for _, t := range over.Tiers {
		i := slices.IndexFunc(p.Tiers, func(have toll.Tier) bool { return have.Above == t.Above })
		if i < 0 {
			p.Tiers = append(p.Tiers, t)
			continue
		}
		maps.Copy(p.Tiers[i].Rates, t.Rates)
	}
	for name, st := range over.ServiceTiers {
		if p.ServiceTiers == nil {
			p.ServiceTiers = map[string]toll.ServiceTier{}
		}
		p.ServiceTiers[name] = st
	}
	return p
}

func zero(p *toll.Price) bool {
	for _, r := range p.Rates {
		if r != 0 {
			return false
		}
	}
	return true
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func read(src string) []byte {
	if !strings.HasPrefix(src, "https://") {
		data, err := os.ReadFile(src)
		if err != nil {
			log.Fatal(err)
		}
		return data
	}
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Get(src)
	if err != nil {
		log.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Fatalf("%s: %s", src, resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Fatal(err)
	}
	return data
}

// longWrite adds the cache write with the vendor's long lifetime where the
// price list leaves it out: Anthropic charges twice the input rate for an
// hour, OpenAI 2.5 times for 12 hours. It does so at every level that has
// rates of its own for input and short writes.
func longWrite(p *toll.Price, factor float64) {
	if p == nil {
		return
	}
	add := func(rates map[toll.Meter]toll.Rate) {
		in, short := rates[toll.InputTokens], rates[toll.CacheWrite5mTokens]
		if _, ok := rates[toll.CacheWrite1hTokens]; !ok && in > 0 && short > 0 {
			rates[toll.CacheWrite1hTokens] = toll.Rate(math.Round(factor * float64(in)))
		}
	}
	tiers := func(ts []toll.Tier) {
		for _, t := range ts {
			add(t.Rates)
		}
	}
	add(p.Rates)
	tiers(p.Tiers)
	for _, st := range p.ServiceTiers {
		add(st.Rates)
		tiers(st.Tiers)
	}
}

func fromModelsDev(c *mdCost, factor float64) *toll.Price {
	p := &toll.Price{Rates: rates(c.mdRates(), factor)}
	for _, t := range c.Tiers {
		if t.Tier.Type != "context" || t.Tier.Size <= 0 {
			continue
		}
		p.Tiers = append(p.Tiers, toll.Tier{Above: int64(t.Tier.Size), Rates: rates(t.mdRates, factor)})
	}
	return p
}

func (c *mdCost) mdRates() mdRates {
	return mdRates{Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite}
}

func rates(r mdRates, factor float64) map[toll.Meter]toll.Rate {
	out := map[toll.Meter]toll.Rate{}
	set := func(m toll.Meter, usd float64, always bool) {
		if usd <= 0 && !always {
			return
		}
		v := usd * factor
		if factor != 1 {
			v = snap(v)
		}
		rate, err := toll.ParseRate(strconv.FormatFloat(v, 'f', 6, 64))
		if err != nil {
			log.Fatal(err)
		}
		out[m] = rate
	}
	set(toll.InputTokens, r.Input, true)
	set(toll.OutputTokens, r.Output, true)
	set(toll.CacheReadTokens, r.CacheRead, false)
	set(toll.CacheWrite5mTokens, r.CacheWrite, false)
	return out
}

// yuanPerDollar are the rates models.dev used to turn the vendors' yuan
// prices into dollars; yuan finds the one each model's prices round best
// with and turns them back.
var yuanPerDollar = []float64{6.6944, 6.68, 6.69, 6.7, 6.72, 6.65}

func yuan(c *mdCost) *toll.Price {
	vals := []float64{c.Input, c.Output, c.CacheRead}
	best, bestErr := yuanPerDollar[0], math.Inf(1)
	for _, r := range yuanPerDollar {
		e := 0.0
		for _, v := range vals {
			if v > 0 {
				x := v * r
				e += math.Abs(x-snap(x)) / x
			}
		}
		if e < bestErr-1e-9 {
			best, bestErr = r, e
		}
	}
	return fromModelsDev(c, best)
}

// snap rounds a yuan price to the precision vendors list them in.
func snap(x float64) float64 {
	step := 0.1
	switch {
	case x < 0.1:
		step = 0.001
	case x < 1:
		step = 0.01
	}
	return math.Round(x/step) * step
}
