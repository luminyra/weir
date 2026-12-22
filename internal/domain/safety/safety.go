// Package safety holds content policies: what a policy looks for in the
// text of requests and responses, and what happens when it finds it.
package safety

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
)

// Action is what a policy does with a match.
type Action string

const (
	// ActionLog lets the text pass and records the match.
	ActionLog Action = "log"
	// ActionMask replaces every character of the match with an asterisk.
	ActionMask Action = "mask"
	// ActionBlock refuses the request, or ends the response.
	ActionBlock Action = "block"
	// ActionSkipped is no choice of a policy: a finding has it when the
	// moderation endpoint gave no answer and the request passed unchecked.
	ActionSkipped Action = "skipped"
)

func (a Action) valid() bool { return a == ActionLog || a == ActionMask || a == ActionBlock }

// The limits of a policy.
const (
	MaxWordLists = 16
	MaxWords     = 10000
	// MaxWordRunes bounds a word, and with it how much of a stream a
	// policy holds back.
	MaxWordRunes = 64
)

// Policy says what weir looks for in the text of the requests and
// responses of the applications and routes it is assigned to.
type Policy struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	// Disabled keeps the policy assigned but checks nothing.
	Disabled bool `json:"disabled"`
	// CheckRequest and CheckResponse choose the direction.
	CheckRequest  bool       `json:"check_request"`
	CheckResponse bool       `json:"check_response"`
	WordLists     []WordList `json:"word_lists"`
	// Detectors are the built-in detectors the policy uses, by name, with
	// what each does with a match.
	Detectors map[string]Action `json:"detectors"`
	// Moderation sends the text of requests to the moderation endpoint of
	// the configuration: log or block when it flags them, empty for off.
	Moderation Action    `json:"moderation,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// WordList is a list of words with what to do when a text has one.
type WordList struct {
	// Name is what findings call the list; they never name the word.
	Name   string   `json:"name"`
	Action Action   `json:"action"`
	Words  []string `json:"words"`
	// Allow are words that suppress a match inside them.
	Allow []string `json:"allow,omitempty"`
	// WholeWords ignores a match that is a part of a longer word, in
	// scripts written with spaces.
	WholeWords bool `json:"whole_words,omitempty"`
}

// Finding is what a policy found in one direction of a request. It never
// holds the text.
type Finding struct {
	Policy string `json:"policy"`
	// Rule is the detector, "words:" and the list's name, or "moderation".
	Rule string `json:"rule"`
	// Stage is StageRequest or StageResponse.
	Stage  string `json:"stage"`
	Action Action `json:"action"`
	Count  int    `json:"count"`
}

// The stages of a finding.
const (
	StageRequest  = "request"
	StageResponse = "response"
)

// The rules that are no detector.
const (
	RuleModeration  = "moderation"
	RuleWordsPrefix = "words:"
)

// Validate checks the policy's fields.
func (p *Policy) Validate() error {
	if err := domain.ValidateName("name", p.Name); err != nil {
		return err
	}
	if _, err := uuid.Parse(p.Name); err == nil || strings.Contains(p.Name, "/") {
		return domain.Invalid("name", "must be neither a UUID nor contain a slash")
	}
	if len(p.WordLists) > MaxWordLists {
		return domain.Invalid("word_lists", "at most 16 lists")
	}
	names, total := map[string]bool{}, 0
	for _, l := range p.WordLists {
		if err := domain.ValidateName("word_lists.name", l.Name); err != nil {
			return err
		}
		if key := strings.ToLower(l.Name); names[key] {
			return domain.Invalid("word_lists.name", "names must be distinct")
		} else {
			names[key] = true
		}
		if !l.Action.valid() {
			return domain.Invalid("word_lists.action", `must be "log", "mask" or "block"`)
		}
		if len(l.Words) == 0 {
			return domain.Invalid("word_lists.words", "must not be empty")
		}
		for _, w := range slices.Concat(l.Words, l.Allow) {
			if n := utf8.RuneCountInString(w); n == 0 || n > MaxWordRunes || !utf8.ValidString(w) || strings.ContainsRune(w, 0) {
				return domain.Invalid("word_lists.words", "each word needs 1 to 64 characters")
			}
		}
		total += len(l.Words) + len(l.Allow)
	}
	if total > MaxWords {
		return domain.Invalid("word_lists", "at most 10000 words in all lists")
	}
	for name, action := range p.Detectors {
		if !slices.Contains(Detectors, name) {
			return domain.Invalid("detectors", "unknown detector "+name+"; use "+strings.Join(Detectors, ", "))
		}
		if !action.valid() {
			return domain.Invalid("detectors."+name, `must be "log", "mask" or "block"`)
		}
	}
	switch p.Moderation {
	case "", ActionLog, ActionBlock:
	default:
		return domain.Invalid("moderation", `must be "log", "block" or empty`)
	}
	if len(p.WordLists) == 0 && len(p.Detectors) == 0 && p.Moderation == "" {
		return domain.Invalid("detectors", "a policy needs a word list, a detector or moderation")
	}
	if !p.CheckRequest && !p.CheckResponse {
		return domain.Invalid("check_request", "check requests, responses or both")
	}
	if p.Moderation != "" && !p.CheckRequest {
		return domain.Invalid("moderation", "checks requests only; set check_request")
	}
	return nil
}
