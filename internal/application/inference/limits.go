package inference

import (
	"cmp"
)

// Limits sets each candidate's context window and output limit, the
// admin's settings of the model at the provider's preset, those of the model
// anywhere, then the synced catalog, zero when unknown, and
// whether the catalog knows its model to reason or not to.
func (r *Router) Limits(st *State, cands []Candidate) {
	for i := range cands {
		c := &cands[i]
		m, _ := st.Model(c.Target.Model)
		if c.Up != nil && c.Up.Preset != "" {
			own, _ := st.Model(c.Up.Preset + "/" + c.Target.Model)
			m.ContextWindow = cmp.Or(own.ContextWindow, m.ContextWindow)
			m.MaxOutputTokens = cmp.Or(own.MaxOutputTokens, m.MaxOutputTokens)
		}
		c.Window, c.Output = m.ContextWindow, m.MaxOutputTokens
		if r.o.Catalog != nil {
			if info, ok := r.o.Catalog.Lookup(c.Target.Model); ok {
				c.Window = cmp.Or(c.Window, info.Context)
				c.Output = cmp.Or(c.Output, info.Output)
				c.Reasons, c.Plain = info.Reasoning, !info.Reasoning
			}
		}
	}
}

// fits reports whether a request of input tokens that may write output
// tokens fits a context window: it does not when they reach 95% of it,
// which leaves room for the estimate's error. An unknown window fits.
func fits(window, input, output int) bool {
	return window == 0 || input+output < window*95/100
}

// Fitting returns the candidates whose context window the request fits,
// and the largest window when none does.
func Fitting(cands []Candidate, input, output int) ([]Candidate, int) {
	out := make([]Candidate, 0, len(cands))
	largest := 0
	for _, c := range cands {
		if fits(c.Window, input, output) {
			out = append(out, c)
		}
		largest = max(largest, c.Window)
	}
	return out, largest
}

// MaxTokens is the output limit to ask a candidate for: the request's own,
// or else the model's known output limit, capped at maxOutput and at the
// room the input leaves in the context window, or else fallback. Only
// upstreams that require a limit, and requests under a budget, use it.
func MaxTokens(c Candidate, requested, input, fallback, maxOutput int) int {
	if requested > 0 {
		return requested
	}
	out := fallback
	if c.Output > 0 {
		out = min(c.Output, maxOutput)
	}
	if c.Window > 0 {
		if room := c.Window*95/100 - input; room < out {
			out = max(room, 1)
		}
	}
	return out
}

// Larger returns the candidates not yet tried whose known context window
// is larger than limit, if one of them is available now.
func (h *Health) Larger(cands []Candidate, tried map[string]bool, limit int) []Candidate {
	var out []Candidate
	available := false
	for _, c := range cands {
		if c.Window > limit && !tried[c.ID()] {
			out = append(out, c)
			if ok, _, _ := h.Available(c); ok {
				available = true
			}
		}
	}
	if !available {
		return nil
	}
	return out
}
