// Package routing holds the model names clients ask for: routes, their
// targets and strategies, and what weir knows of upstream models.
package routing

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// Strategy is how a route picks among its targets.
type Strategy string

// The strategies.
const (
	// StrategyPriority uses the targets with the highest priority that
	// can take the request, picking among them by weight.
	StrategyPriority Strategy = "priority"
	// StrategyWeighted picks among all targets by weight.
	StrategyWeighted Strategy = "weighted"
	// StrategyFastest picks the target, and the credential, that
	// answered fastest lately: the shortest time to the first token
	// plus a reply's generation at the measured output speed. Targets
	// not measured yet go first, and a small share of requests go to a
	// random target to measure it again.
	StrategyFastest Strategy = "fastest"
	// StrategyQuota picks, among the targets and credentials with
	// allowance left, the one whose allowance renews soonest, so that
	// less of it is lost at the reset. See [upstream.Quota.Rank].
	StrategyQuota Strategy = "quota"
	// StrategyLeastLoaded ranks available credentials by occupied share.
	StrategyLeastLoaded Strategy = "least_loaded"
)

// The kinds of route, by the API that serves them.
const (
	// KindChat routes serve the chat, messages, responses and Gemini APIs.
	KindChat = "chat"
	// KindEmbedding routes serve POST /v1/embeddings.
	KindEmbedding = "embedding"
	// KindRerank routes serve POST /v1/rerank.
	KindRerank = "rerank"
	// KindTranscription routes serve POST /v1/audio/transcriptions and
	// POST /v1/audio/translations.
	KindTranscription = "transcription"
	// KindSpeech routes serve POST /v1/audio/speech.
	KindSpeech = "speech"
	// KindImage routes serve POST /v1/images/generations and
	// /v1/images/edits.
	KindImage = "image"
)

// MaxQueueWaitMillis caps how long a route lets a request wait for
// capacity: ten minutes, which a credential paced a request a minute
// needs for a few queued requests.
const MaxQueueWaitMillis = 600000

// Route is a model name that clients ask for, served by one or more
// targets.
type Route struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	// Kind is the API the route serves: KindChat, the default,
	// KindEmbedding, KindRerank, KindTranscription, KindSpeech or
	// KindImage.
	Kind     string   `json:"kind"`
	Strategy Strategy `json:"strategy"`
	// QueueLimit and QueueWaitMillis bound waiting for upstream capacity:
	// a credential at its concurrency limit, or the next start a paced
	// credential allows.
	QueueLimit      int `json:"queue_limit,omitempty"`
	QueueWaitMillis int `json:"queue_wait_ms,omitempty"`
	// Sticky keeps a client's requests on the same target while it can
	// take them, so that provider-side prompt caches keep hitting. It is
	// false when Stickiness is StickyOff.
	Sticky bool `json:"sticky"`
	// Stickiness says how a sticky route keeps a session: StickyAuto,
	// the default, StickySession or StickyOff. Empty takes it from
	// Sticky.
	Stickiness Stickiness `json:"stickiness"`
	Targets    []Target   `json:"targets"`
	// Rewrite changes the requests sent to the route's targets, before
	// the rules of nested routes and of the providers.
	Rewrite []rewrite.Rule `json:"rewrite,omitempty"`
	// WebSearch, when set, overrides the web search mode of the route's
	// providers for requests to the route: native, off or reject.
	WebSearch string `json:"web_search,omitempty"`
	// SafetyPolicy is the content policy of the route's requests, by ID,
	// which applies besides the application's; nil for none.
	SafetyPolicy *uuid.UUID `json:"safety_policy,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Stickiness is how a route keeps a client session on one target.
type Stickiness string

const (
	// StickyAuto keeps a session on the target and credential that last
	// served it while their prompt cache is likely warm, and lets the
	// strategy choose again once it has gone cold.
	StickyAuto Stickiness = "auto"
	// StickySession keeps a session on one target and credential for as
	// long as they are healthy, chosen by rendezvous hashing.
	StickySession Stickiness = "session"
	// StickyOff lets the strategy choose for every request.
	StickyOff Stickiness = "off"
)

// Target is one provider model behind a route, or another route.
type Target struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// Route names another route of the same kind instead of a provider
	// model: the outer route picks it as one member, and its own
	// strategy picks among its targets.
	Route string `json:"route,omitempty"`
	// Priority orders targets for StrategyPriority: higher goes first.
	Priority int `json:"priority,omitempty"`
	// Weight shares requests among targets of one priority; zero means 1.
	// It is at most MaxWeight.
	Weight int `json:"weight,omitempty"`
}

// Is reports whether the route is of a kind; a route without one is a
// chat route.
func (r *Route) Is(kind string) bool {
	if r.Kind == "" {
		return kind == KindChat
	}
	return r.Kind == kind
}

// Validate checks the route's fields.
func (r *Route) Validate() error {
	if err := domain.ValidateName("name", r.Name); err != nil {
		return err
	}
	if strings.Contains(r.Name, "/") {
		return domain.Invalid("name", "must not contain /, which addresses a provider directly")
	}
	switch r.Kind {
	case "":
		r.Kind = KindChat
	case KindChat, KindEmbedding, KindRerank, KindTranscription, KindSpeech, KindImage:
	default:
		return domain.Invalid("kind", `must be "chat", "embedding", "rerank", "transcription", "speech" or "image"`)
	}
	switch r.Strategy {
	case "":
		r.Strategy = StrategyPriority
	case StrategyPriority, StrategyWeighted, StrategyFastest, StrategyQuota, StrategyLeastLoaded:
	default:
		return domain.Invalid("strategy", `must be "priority", "weighted", "fastest", "quota" or "least_loaded"`)
	}
	if r.QueueLimit < 0 || r.QueueLimit > 128 {
		return domain.Invalid("queue_limit", "must be between 0 and 128")
	}
	if r.QueueWaitMillis < 0 || r.QueueWaitMillis > MaxQueueWaitMillis {
		return domain.Invalid("queue_wait_ms", "must be between 0 and 600000")
	}
	if (r.QueueLimit == 0) != (r.QueueWaitMillis == 0) {
		return domain.Invalid("queue_limit", "set both queue_limit and queue_wait_ms, or use zero for both")
	}
	switch r.Stickiness {
	case "":
		r.Stickiness = StickyOff
		if r.Sticky {
			r.Stickiness = StickyAuto
		}
	case StickyAuto, StickySession, StickyOff:
	default:
		return domain.Invalid("stickiness", `must be "auto", "session" or "off"`)
	}
	r.Sticky = r.Stickiness != StickyOff
	if err := upstream.ValidRouteWebSearch(r.WebSearch); err != nil {
		return err
	}
	if len(r.Targets) == 0 {
		return domain.Invalid("targets", "must not be empty")
	}
	for i, t := range r.Targets {
		field := "targets[" + strconv.Itoa(i) + "]"
		switch {
		case t.Route != "" && (t.Provider != "" || t.Model != ""):
			return domain.Invalid(field, "names a route or a provider and a model, not both")
		case t.Route != "" && strings.EqualFold(t.Route, r.Name):
			return domain.Invalid(field, "a route cannot be its own target")
		case t.Route == "" && (t.Provider == "" || t.Model == ""):
			return domain.Invalid(field, "needs a provider and a model, or a route")
		}
		if t.Weight < 0 || t.Weight > MaxWeight {
			return domain.Invalid(field+".weight", "must be between 0 and 1000000")
		}
	}
	return rewrite.Validate(r.Rewrite)
}

// MaxNesting is how deep routes may nest: a route's target may be a
// route whose target is a route, and so on, this many levels down.
const MaxNesting = 3

// Nesting checks the targets of r that name routes, recursively, among
// routes by lower-case name: each must exist and be of r's kind, no route
// may lead back to itself, and routes may nest MaxNesting levels at most.
func Nesting(r *Route, routes map[string]*Route) error {
	var walk func(r *Route, stack []string) (int, error)
	walk = func(r *Route, stack []string) (int, error) {
		stack = append(stack, strings.ToLower(r.Name))
		depth := 0
		for _, t := range r.Targets {
			if t.Route == "" {
				continue
			}
			key := strings.ToLower(t.Route)
			if slices.Contains(stack, key) {
				return 0, domain.Invalid("targets", "route "+r.Name+" leads back to route "+t.Route)
			}
			inner, ok := routes[key]
			if !ok {
				return 0, domain.Invalid("targets", "route "+t.Route+" does not exist")
			}
			if !inner.Is(kindOf(r)) {
				return 0, domain.Invalid("targets", "route "+t.Route+" is of kind "+kindOf(inner)+", not "+kindOf(r))
			}
			d, err := walk(inner, stack)
			if err != nil {
				return 0, err
			}
			depth = max(depth, d+1)
		}
		if depth > MaxNesting {
			return 0, domain.Invalid("targets", fmt.Sprintf("routes nest %d levels below route %s; at most %d may", depth, r.Name, MaxNesting))
		}
		return depth, nil
	}
	_, err := walk(r, nil)
	return err
}

func kindOf(r *Route) string {
	if r.Kind == "" {
		return KindChat
	}
	return r.Kind
}

// Model is what weir knows about an upstream model beyond its name: an
// optional price that overrides the configured catalogs.
type Model struct {
	Name  string      `json:"name"`
	Price *toll.Price `json:"price,omitempty"`
	// ContextWindow is the model's context length in tokens; routing
	// skips a target whose window a request does not fit. Zero leaves it
	// to the catalog.
	ContextWindow int `json:"context_window,omitempty"`
	// MaxOutputTokens is the most tokens a reply may have, which weir asks
	// for when a request sets no limit and the upstream needs one. Zero
	// leaves it to the catalog.
	MaxOutputTokens int       `json:"max_output_tokens,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Validate checks the model's fields.
func (m *Model) Validate() error {
	if err := domain.ValidateName("name", m.Name); err != nil {
		return err
	}
	if m.Price != nil {
		if err := m.Price.Validate(); err != nil {
			return domain.Invalid("price", err.Error())
		}
	}
	if m.ContextWindow < 0 || m.MaxOutputTokens < 0 {
		return domain.Invalid("context_window", "limits must not be negative")
	}
	return nil
}

// MaxWeight is the largest target weight, which keeps the sum of a
// route's weights far from overflowing.
const MaxWeight = 1_000_000
