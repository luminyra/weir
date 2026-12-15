package routes

import (
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"time"
)

// ModelInfo is what models.dev knows about a model.
type ModelInfo struct {
	Name string `json:"name,omitempty"`
	// Context is the context window in tokens.
	Context int `json:"context,omitzero"`
	// Output is the most tokens a reply may have.
	Output    int      `json:"output,omitzero"`
	Input     []string `json:"input_modalities,omitempty"`
	Outputs   []string `json:"output_modalities,omitempty"`
	Reasoning bool     `json:"reasoning,omitzero"`
	ToolCall  bool     `json:"tool_call,omitzero"`
	// Providers are the models.dev providers that list the model.
	Providers []string `json:"providers,omitempty"`
}

// CatalogSource is a stored copy of one model catalog.
type CatalogSource struct {
	Name string `json:"source"`
	URL  string `json:"url"`
	// Data is the parsed copy: a map of ModelInfo for models.dev, a list of
	// toll entries for LiteLLM.
	Data      jsontext.Value `json:"-"`
	Models    int            `json:"models"`
	SyncedAt  time.Time      `json:"synced_at,omitzero"`
	CheckedAt time.Time      `json:"checked_at,omitzero"`
	// Error is why the last sync failed, empty when it succeeded.
	Error string `json:"error,omitempty"`
}

// SyncReport is the outcome of syncing one catalog source.
type SyncReport struct {
	Source string `json:"source"`
	// Skipped is set when another instance synced the source within the
	// interval.
	Skipped bool   `json:"skipped,omitzero"`
	Error   string `json:"error,omitempty"`
	Models  int    `json:"models"`
	// Added and Removed are the models that came and went; Repriced the
	// ones whose price changed. They are empty on the first sync.
	Added    []string `json:"added,omitempty"`
	Removed  []string `json:"removed,omitempty"`
	Repriced []string `json:"repriced,omitempty"`
	// First is set on a source's first successful sync.
	First bool `json:"first,omitzero"`
}

// Changed reports whether the sync changed the stored copy's models or
// prices.
func (r SyncReport) Changed() bool {
	return r.First || len(r.Added)+len(r.Removed)+len(r.Repriced) > 0
}

// Summary describes the changes of reports in one line, naming at most
// a few models of each kind.
func Summary(reports []SyncReport) string {
	var parts []string
	for _, r := range reports {
		if !r.Changed() || r.First {
			continue
		}
		var bits []string
		for _, c := range []struct {
			what  string
			names []string
		}{{"new", r.Added}, {"removed", r.Removed}, {"repriced", r.Repriced}} {
			if len(c.names) > 0 {
				bits = append(bits, fmt.Sprintf("%d %s (%s)", len(c.names), c.what, few(c.names)))
			}
		}
		parts = append(parts, r.Source+": "+strings.Join(bits, ", "))
	}
	return strings.Join(parts, "; ")
}

func few(names []string) string {
	const n = 5
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:n], ", ") + fmt.Sprintf(" and %d more", len(names)-n)
}
