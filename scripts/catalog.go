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
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/toll"
)

// checked is the day the curated list and prices were checked against
// the vendors' pricing pages.
const checked = "2026-12-16"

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
	// free marks a model the vendor does not charge for; other models
	// whose rates are all zero stay unpriced.
	free bool
}

var vendors = []vendor{
	{preset: "anthropic", md: "anthropic", currency: "USD", source: "https://platform.claude.com/docs/en/about-claude/pricing", models: []pick{
		{id: "claude-fable-5-2", route: "claude-fable"},
		{id: "claude-opus-5-5", route: "claude-opus"},
		{id: "claude-sonnet-5-5", route: "claude-sonnet"},
		{id: "claude-haiku-5-5", route: "claude-haiku"},
	}},
	{preset: "openai", md: "openai", currency: "USD", source: "https://developers.openai.com/api/docs/pricing", models: []pick{
		{id: "gpt-6.3-astra", route: "gpt-astra"},
		{id: "gpt-6.2-sol", route: "gpt-sol"},
		{id: "gpt-6.1-terra", route: "gpt-terra"},
		{id: "gpt-6-luna", route: "gpt-luna"},
		{id: "text-embedding-3-large"},
		{id: "text-embedding-3-small"},
	}},
	{preset: "gemini", md: "google", ll: "gemini/", currency: "USD", source: "https://ai.google.dev/gemini-api/docs/pricing", models: []pick{
		{id: "gemini-4-carbon"},
		{id: "gemini-4-neon"},
		{id: "gemini-4-hydrogen"},
		{id: "gemini-3.8-flash", route: "gemini-flash"},
		{id: "gemini-3.5-flash-lite", route: "gemini-flash-lite"},
		{id: "gemini-embedding-2"},
	}},
	{preset: "xai", md: "xai", ll: "xai/", currency: "USD", source: "https://docs.x.ai/docs/models", models: []pick{
		{id: "grok-4.7", route: "grok"},
		{id: "grok-4.3"},
	}},
	{preset: "mistral", md: "mistral", ll: "mistral/", currency: "USD", source: "https://mistral.ai/pricing#api-pricing", models: []pick{
		{id: "mistral-large-latest", route: "mistral-large"},
		{id: "mistral-small-latest", route: "mistral-small"},
		{id: "ministral-8b-latest", route: "ministral-8b"},
		{id: "mistral-embed"},
	}},
	{preset: "groq", md: "groq", ll: "groq/", currency: "USD", source: "https://groq.com/pricing", models: []pick{
		{id: "openai/gpt-oss-120b", route: "gpt-oss-120b"},
		{id: "openai/gpt-oss-20b", route: "gpt-oss-20b"},
		{id: "qwen/qwen3.8-27b", route: "qwen3.8-27b"},
	}},
	{preset: "cohere", md: "cohere", currency: "USD", source: "https://cohere.com/pricing", models: []pick{
		{id: "command-a-03-2025", route: "command-a"},
		{id: "command-a-reasoning-08-2025", route: "command-a-reasoning"},
		{id: "embed-v4.0", ll: "cohere/embed-v4.0"},
		{id: "rerank-v3.5"},
	}},
	{preset: "voyage", ll: "voyage/", currency: "USD", source: "https://docs.voyageai.com/docs/pricing", models: []pick{
		{id: "voyage-4-large"},
		{id: "voyage-4"},
		{id: "voyage-4-lite"},
		{id: "voyage-code-4"},
		{id: "rerank-3", route: "voyage-rerank"},
	}},
	{preset: "jina", currency: "USD", source: "https://jina.ai/api-dashboard/rate-limit", models: []pick{
		{id: "jina-embeddings-v5-text-small"},
		{id: "jina-reranker-v3.5", route: "jina-reranker"},
	}},
	{preset: "deepseek", md: "deepseek", ll: "deepseek/", currency: "USD", source: "https://api-docs.deepseek.com/quick_start/pricing", models: []pick{
		{id: "deepseek-flash"},
		{id: "deepseek-v4-pro"},
	}},
	{preset: "openrouter", md: "openrouter", ll: "openrouter/", currency: "USD", source: "https://openrouter.ai/models", models: []pick{
		{id: "anthropic/claude-sonnet-5.5", route: "claude-sonnet"},
		{id: "anthropic/claude-opus-5.5", route: "claude-opus"},
		{id: "openai/gpt-6.2-sol", route: "gpt-sol"},
		{id: "google/gemini-4-neon", route: "gemini-4-neon"},
		{id: "deepseek/deepseek-v4.1-flash-1214", route: "deepseek-flash"},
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
	{preset: "moonshot", md: "moonshotai-cn", currency: "CNY", source: "https://platform.moonshot.cn/docs/pricing/chat", models: []pick{
		{id: "kimi-k3.1-pro", route: "kimi"},
		{id: "kimi-k3.1-pro-highspeed"},
		{id: "kimi-k3"},
	}},
	{preset: "zhipu", md: "zhipuai", currency: "CNY", source: "https://open.bigmodel.cn/pricing", models: []pick{
		{id: "glm-5.4", route: "glm"},
		{id: "glm-5.3-flashx"},
		{id: "glm-5.3-flash"},
		{id: "glm-5v-turbo"},
		{id: "glm-4.7-flash", free: true},
	}},
	{preset: "bailian", md: "alibaba-cn", currency: "CNY", source: "https://help.aliyun.com/zh/model-studio/model-pricing", models: []pick{
		{id: "qwen4-max", route: "qwen-max"},
		{id: "qwen3.7-plus", route: "qwen-plus"},
		{id: "qwen3.8-flash", route: "qwen-flash"},
		{id: "qwen4-35b-a3b"},
	}},
	{preset: "volcengine", md: "volcengine", currency: "CNY", source: "https://www.volcengine.com/docs/82379/1544106", models: []pick{
		{id: "doubao-seed-2-2-turbo-261215", route: "doubao-seed-turbo"},
		{id: "doubao-seed-2-1-pro-260915", route: "doubao-seed-pro"},
		{id: "doubao-seed-2-1-lite-260915", route: "doubao-seed-lite"},
		{id: "doubao-seed-2-0-mini-260428", route: "doubao-seed-mini"},
		{id: "deepseek-v4-1-flash-1214-261214", route: "deepseek-flash"},
		{id: "kimi-k3-1-pro-261024", route: "kimi"},
		{id: "glm-5-4-261123", route: "glm"},
	}},
	{preset: "minimax", md: "minimax-cn", currency: "CNY", source: "https://platform.minimaxi.com/docs/guides/pricing", models: []pick{
		{id: "MiniMax-M4", route: "minimax"},
		{id: "MiniMax-M4-Highspeed"},
		{id: "MiniMax-M3.1-Flash"},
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
			if v.preset == "anthropic" || strings.Contains(pk.id, "anthropic.") {
				oneHour(m.Price)
			}
			if !hasMD && !hasLL {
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

// oneHour adds Anthropic's one-hour cache write, twice the input rate,
// where the price list leaves it out.
func oneHour(p *toll.Price) {
	if p == nil {
		return
	}
	if in, ok := p.Rates[toll.InputTokens]; ok {
		if _, ok := p.Rates[toll.CacheWrite1hTokens]; !ok {
			p.Rates[toll.CacheWrite1hTokens] = 2 * in
		}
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
