package gateway

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/upstream"
	"github.com/luminyra/weir/internal/port/gateway/translate/tools"
	"github.com/luminyra/weir/internal/port/gateway/translate/websearch"
)

// unpricedFeature is the error kind of a request refused for a feature that
// weir can neither price nor hold to the key's models.
const unpricedFeature = "unpriced_feature"

// demand is what a request, as the upstream gets it, asks for that decides
// what it may cost.
type demand struct {
	// tier is the service tier or speed, as the request names it.
	tier string
	// answers is how many answers it asks for, at least one, and limit the
	// most tokens of each, zero when it does not say.
	answers, limit int64
	// total is the max_completion_tokens among them, and apart says that limit
	// leaves out reasoning, which the model may write beside it.
	total int64
	apart bool
	// oddLimit says that it sets a limit weir does not read as one, such as -1.
	oddLimit bool
	// background asks for an answer that is written after the response.
	background bool

	// extras are the features weir has no price for.
	extras []extra
	// members are the names of the body's members.
	members []string
}

// extra is a feature of a request that costs more than the tokens of its
// model, or has another model answer.
type extra struct {
	// member is the body's member that asks for it.
	member string
	// tool is the type of a hosted tool; what names any other feature.
	tool, what string
	// models are the models it names.
	models []string
	// never says that no key or setting allows it.
	never bool
}

// routed are the members with which gateways and vendors let a request choose
// other models, providers or plugins than the target's.
var routed = []string{"models", "fallbacks", "context_window_fallbacks", "content_policy_fallbacks", "route", "preset", "plugins",
	"provider", "providerOptions", "provider_options"}

// read are the members weir reads. A server that ignores the case of names
// would take one written otherwise, which weir does not see.
var read = append([]string{"model", "stream", "n", "max_tokens", "max_completion_tokens", "max_output_tokens", "service_tier", "speed",
	"inference_geo", "background", "deferred", "tools", "input", "web_search_options", "enable_search", "search_parameters", "web_search", "enable_enhancement",
	"force_search_enhancement"}, routed...)

// freeTools are the types of tools that cost no more than their tokens, or
// whose calls weir counts and prices, by dialect and without the date of
// their version. A client runs most of them itself.
var freeTools = map[string][]string{
	upstream.DialectOpenAI: {"", "function", "custom", "web_search", "web_search_preview", "web_search_premium"},
	upstream.DialectResponses: {"function", "custom", "local_shell", "apply_patch", "computer", "computer_use", "computer_use_preview",
		"mcp", "tool_search", "programmatic_tool_calling", "web_search", "web_search_preview"},
	upstream.DialectAnthropic: {"", "custom", "bash", "text_editor", "computer", "memory", "web_search", "web_fetch",
		"tool_search_tool_regex", "tool_search_tool_bm25", "mcp_toolset"},
	upstream.DialectGemini: {"functiondeclarations", "googlesearch", "urlcontext", "codeexecution", "computeruse", "mcpservers"},
}

// readDemand reads what a body of an upstream dialect asks for.
func readDemand(dialect string, body []byte) (demand, error) {
	d := demand{answers: 1}
	var err error
	if dialect == upstream.DialectGemini {
		err = rewrite.Each(body, d.gemini)
	} else {
		err = rewrite.Each(body, func(name string, v jsontext.Value) { d.member(dialect, name, v) })
	}
	if err == nil && !slices.Contains(d.members, "messages") {
		// The vendors' search APIs take the settings of a chat in an object
		// of their own.
		for _, name := range []string{"parameters", "completion_args"} {
			if slices.Contains(d.members, name) {
				err = rewrite.Each(body, func(n string, v jsontext.Value) {
					if n == name {
						_ = rewrite.Each(v, func(n string, v jsontext.Value) { d.member(dialect, n, v) })
					}
				})
			}
		}
	}
	return d, err
}

// member reads one member of a request in any dialect but Gemini's.
func (d *demand) member(dialect, name string, v jsontext.Value) {
	d.members = append(d.members, name)
	add := func(e extra) {
		e.member = name
		d.extras = append(d.extras, e)
	}
	if unset(v) {
		return
	}
	switch name {
	case "n":
		if dialect == upstream.DialectOpenAI {
			d.answers = max(d.answers, count(v))
		}
	case "max_tokens", "max_completion_tokens":
		if dialect == upstream.DialectOpenAI || name == "max_tokens" && dialect == upstream.DialectAnthropic {
			d.limited(v)
			if name == "max_completion_tokens" {
				d.total = max(d.total, count(v))
			}
		}
	case "max_output_tokens":
		if dialect == upstream.DialectResponses {
			d.limited(v)
		}
	case "service_tier":
		// Anthropic's only chooses whether to use capacity paid for in
		// advance.
		if dialect != upstream.DialectAnthropic {
			d.at(name, str(v), add)
		}
	case "speed":
		d.at(name, str(v), add)
	case "inference_geo":
		if geo := str(v); geo != "global" && geo != "not_available" {
			add(extra{what: "inference_geo"})
		}
	case "background", "deferred": // OpenAI's name for it, and xAI's in Chat Completions
		d.background = true
		add(extra{what: name, never: true})
	case "tools", "input":
		for _, t := range tools.Find(dialect, name, v, func(t *tools.Tool) bool { return !freeTool(dialect, t) }) {
			add(extra{tool: cmp.Or(t.Kind(), "unnamed"), models: t.Models})
		}
	default:
		if slices.Contains(routed, name) {
			add(extra{what: name, models: tools.Models(v)})
			return
		}
		if i := slices.IndexFunc(read, func(r string) bool { return strings.EqualFold(r, name) }); i >= 0 && !slices.Contains(read, name) {
			add(extra{what: name, never: true})
		}
	}
}

// at notes a service tier or speed. A request names one that is not the
// standard at most.
func (d *demand) at(name, tier string, add func(extra)) {
	switch {
	case inference.PriceTier(toll.Price{}, tier) == "":
	case d.tier != "" && !strings.EqualFold(d.tier, tier):
		add(extra{what: name + " beside another tier"})
	default:
		d.tier = tier
	}
}

// limited reads an output limit.
func (d *demand) limited(v jsontext.Value) {
	n := count(v)
	d.limit, d.oddLimit = max(d.limit, n), d.oddLimit || n == 0
}

// freeTool reports a tool that costs no more than its tokens, or whose calls
// weir counts and prices.
func freeTool(dialect string, t *tools.Tool) bool {
	switch t.Kind() {
	case "shell":
		return dialect == upstream.DialectResponses && t.Environment == "local"
	case "builtin_function":
		return dialect == upstream.DialectOpenAI && t.Function == "$web_search"
	}
	return slices.Contains(freeTools[dialect], t.Kind())
}

// gemini reads one member of a Gemini request, whose names the API takes in
// camel and in snake case.
func (d *demand) gemini(name string, v jsontext.Value) {
	d.members = append(d.members, name)
	add := func(e extra) {
		e.member = name
		d.extras = append(d.extras, e)
	}
	if unset(v) {
		return
	}
	switch fold(name) {
	case "servicetier":
		d.at(name, str(v), add)
	case "generationconfig":
		_ = rewrite.Each(v, func(name string, v jsontext.Value) {
			switch fold(name) {
			case "candidatecount":
				d.answers = max(d.answers, count(v))
			case "maxoutputtokens":
				if !unset(v) {
					d.limited(v)
				}
			}
		})
	case "tools":
		list := []jsontext.Value{v} // a single one stands for a list
		if v.Kind() == '[' {
			list, _ = elements(v)
		}
		for _, t := range list {
			_ = rewrite.Each(t, func(tool string, v jsontext.Value) {
				if !unset(v) && !slices.Contains(freeTools[upstream.DialectGemini], fold(tool)) {
					add(extra{tool: tool})
				}
			})
		}
	}
}

func fold(name string) string { return strings.ToLower(strings.ReplaceAll(name, "_", "")) }

// unset reports a member that asks for nothing: null, false, "" or an empty
// list. An empty object turns a feature on.
func unset(v jsontext.Value) bool {
	switch v.Kind() {
	case 0, 'n', 'f':
		return true
	case '"':
		return str(v) == ""
	case '[':
		dec := jsontext.NewDecoder(bytes.NewBuffer(v))
		_, err := dec.ReadToken()
		return err == nil && dec.PeekKind() == ']'
	}
	return false
}

func str(v jsontext.Value) string {
	if v.Kind() != '"' {
		return ""
	}
	var s string
	_ = json.Unmarshal(v, &s)
	return s
}

// count reads a positive number, also one in a string, as some servers do.
func count(v jsontext.Value) int64 {
	s := string(v)
	if v.Kind() == '"' {
		s = strings.TrimSpace(str(v))
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) || !(n > 0) {
		return 0
	}
	return int64(min(math.Ceil(n), math.MaxInt32))
}

// errRefused is why a target cannot take a request, for the client to read.
type errRefused struct{ msg string }

func (e *errRefused) Error() string { return e.msg }

// demand reads what the request sent to c asks for, and refuses what weir can
// neither price nor hold to the key's models. sent is the request before the
// rewrite rules of plan: what only they put there is the admin's choice.
func (x *exchange) demand(c inference.Candidate, plan rewrite.Plan, sent, body []byte, price toll.Price, found bool) (demand, error) {
	switch x.op {
	case upstream.OpGenerate, upstream.OpEmbed, upstream.OpRerank, upstream.OpDecide:
	default:
		return demand{answers: 1}, nil // the audio and image APIs price their own
	}
	dialect := x.errorDialect(c).Name() // a search adapter may speak another than the endpoint
	d, err := readDemand(dialect, body)
	if err != nil {
		return d, err
	}
	if x.limits != nil {
		x.limits(c).read(&d, c, func() bool { return x.reasoning == reasoningOn || asksToReason(body) == reasoningOn })
	}
	unlisted := found && !inference.TierPriced(price, d.tier)
	if len(d.extras) == 0 && !unlisted {
		return d, nil
	}
	before, err := readDemand(dialect, sent)
	if err != nil {
		return d, err
	}
	ruled := func(member string) bool { return plan.Sets(member) || !slices.Contains(before.members, member) }
	p := x.call.Caller
	for _, e := range d.extras {
		what := e.what
		if e.tool != "" {
			what = "the hosted tool " + strconvQuote(e.tool)
		}
		if ruled(e.member) {
			continue
		}
		for _, m := range e.models {
			if !p.Allows(m) {
				return d, &errRefused{"this key may not use model " + strconvQuote(m) + ", which " + what + " names"}
			}
		}
		if !e.never && (x.ownAccount || e.tool != "" && x.toolAllowed(e.tool)) {
			continue
		}
		if e.tool != "" {
			return d, &errRefused{what + " is billed apart from tokens, and weir has no price for it; leave it out, or ask an admin about gateway.hosted_tools"}
		}
		return d, &errRefused{strconvQuote(what) + " changes what the request costs or which model answers, and weir has no price for that; leave it out, or ask an admin to set it with a rewrite rule"}
	}
	if unlisted && !x.ownAccount && slices.ContainsFunc(before.tierMembers(), func(m string) bool { return !ruled(m) }) {
		return d, &errRefused{"model " + strconvQuote(x.model) + " has no price for the service tier or speed " + strconvQuote(d.tier) + "; leave it out, or ask an admin to add it to the model's price"}
	}
	return d, nil
}

// tierMembers are the members that name a tier or speed.
func (d demand) tierMembers() []string {
	var out []string
	for _, m := range d.members {
		if f := fold(m); f == "servicetier" || f == "speed" {
			out = append(out, m)
		}
	}
	return out
}

// toolAllowed reports a hosted tool that the admin lets clients use without a
// price. What it costs is not known, so a request whose cost has to be may
// not.
func (x *exchange) toolAllowed(tool string) bool {
	return slices.ContainsFunc(x.g.o.HostedTools, func(t string) bool { return fold(t) == fold(tool) }) &&
		!x.call.Durable(x.g.o.Ledger) && !x.budgeted()
}

// budgeted reports a request that a budget may refuse.
func (x *exchange) budgeted() bool {
	return x.g.o.Budget != nil && slices.ContainsFunc(x.call.Budgets, func(b budget.Budget) bool { return len(b.Limits) > 0 })
}

// limitOutput gives a request under a budget that sets no output limit the one
// that weir asks for where the upstream needs one, when the model can write
// more: the budgets would otherwise hold a price that few answers come near, and
// refuse the request for it. The limit goes upstream, so that the answer costs no
// more than they hold: it covers the reasoning, and without a member that does
// there is none. A caller's own account takes none, a rewrite rule that sets or
// removes the member decides, and one that caps it caps this limit too.
func (x *exchange) limitOutput(c inference.Candidate, plan rewrite.Plan, d *demand, body []byte) []byte {
	if x.limits == nil || x.ownAccount || !x.budgeted() || d.limit > 0 || d.oddLimit {
		return body
	}
	limit := int64(x.g.maxTokens(c, 0, x.input))
	if limit >= x.g.outputLimit(c, demand{}, x.input) {
		return body
	}
	limits := x.limits(c)
	at := limits.at
	if d.apart {
		if at = limits.whole; at == "" {
			return body
		}
		if limits.most > 0 {
			limit = min(limit, limits.most)
		}
	}
	top, rest, _ := strings.Cut(at, ".")
	if top == "generationConfig" && slices.Contains(d.members, "generation_config") {
		top = "generation_config" // the API takes either name, not both
		at = top + "." + rest
	}
	if plan.Sets(top) || plan.Removes(at) {
		return body
	}
	if most, ok := plan.Cap(func(path string) bool { return sameLimit(path, at) }); ok {
		if most < 1 {
			return body // no limit to ask for
		}
		limit = min(limit, int64(min(most, math.MaxInt32)))
	}
	set := false
	out, err := rewrite.Edit(body, at, true, func(jsontext.Value, bool) (jsontext.Value, rewrite.Op) {
		set = true
		return jsontext.Value(strconv.FormatInt(limit, 10)), rewrite.Write
	})
	if err != nil || !set {
		return body
	}
	d.limit, d.apart = limit, false
	return out
}

// sameLimit reports two paths that name one output limit: in either spelling of
// Gemini's names, and by the older or the newer name in Chat Completions.
func sameLimit(a, b string) bool {
	name := func(path string) string { return strings.Replace(fold(path), "maxcompletiontokens", "maxtokens", 1) }
	return name(a) == name(b)
}

// outputLimits is how a target's request limits its output.
type outputLimits struct {
	// at is the path of the member that does.
	at string
	// apart says that max_tokens leaves out the reasoning of a model there. The
	// path of a member that covers it is whole, empty when there is none, and
	// most the largest value that one takes, zero when only the model limits it.
	apart bool
	whole string
	most  int64
}

// limitsOf returns how requests to c, through a search adapter if there is one,
// limit their output.
func limitsOf(c inference.Candidate, ad *websearch.Adapter) outputLimits {
	dialect, preset, l := c.Endpoint.Dialect, c.Up.Preset, outputLimits{}
	if ad != nil {
		dialect, l.at = ad.Wire, ad.LimitAt(c.Target.Model)
		if ad.Name == upstream.SearchDashScope {
			preset = upstream.PresetBailian // whose native API it is
		}
	}
	if l.at == "" {
		l.at = limitMember(dialect, c.Endpoint.Compat)
	}
	l.apart = upstream.LimitsAnswer(preset, dialect, c.Target.Model)
	if l.apart && dialect == upstream.DialectOpenAI {
		if most, ok := upstream.TotalLimit(preset, c.Target.Model); ok {
			l.whole, l.most = strings.Replace(l.at, "max_tokens", "max_completion_tokens", 1), int64(most)
		}
	}
	return l
}

// read settles what the limits of a request to c cover; asks reports one that
// asks the model to reason. The catalog tells the models that do not, but is not
// relied on for those new enough to take a limit of the whole output.
func (l outputLimits) read(d *demand, c inference.Candidate, asks func() bool) {
	if d.apart = l.apart && (l.whole != "" || !c.Plain || asks()); !d.apart {
		return
	}
	if l.whole != "" && d.total > 0 {
		d.limit, d.apart = d.total, false
	}
}

// limitMember is where a request in a dialect takes its output limit.
func limitMember(dialect string, compat bool) string {
	switch {
	case dialect == upstream.DialectResponses:
		return "max_output_tokens"
	case dialect == upstream.DialectGemini:
		return "generationConfig.maxOutputTokens"
	case dialect == upstream.DialectOpenAI && !compat:
		return "max_completion_tokens"
	}
	return "max_tokens"
}

// outputLimit is the most tokens the answers to a request may have together:
// its limit for each or, when it sets none that covers the reasoning, all that the
// model can write.
func (g *Gateway) outputLimit(c inference.Candidate, d demand, input int) int64 {
	limit := d.limit
	if limit == 0 || d.apart {
		limit = max(limit, int64(inference.MaxTokens(c, 0, input, g.o.DefaultMaxTokens, math.MaxInt32)))
	}
	return max(d.answers, 1) * limit
}
