// Package spend holds the budgets that cap the spending of applications,
// keys, members and projects.
package spend

import (
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/toll"
	"github.com/luminyra/toll/budget"

	"github.com/luminyra/weir/internal/domain"
)

// Subject kinds of budgets.
const (
	SubjectApplication = "application"
	// SubjectResources is an application template enforced independently
	// for each pair of end user and resource.
	SubjectResources = "resources"
	SubjectKey       = "key"
	SubjectMember    = "member"
	SubjectProject   = "project"
)

// Subject returns the budget subject of a kind and ID, such as
// "member:0193...".
func Subject(kind, id string) string { return kind + ":" + id }

// IsResource reports whether the subject is specific to an end user's
// resource or its application template.
func IsResource(subject string) bool {
	return strings.HasPrefix(subject, SubjectResources+":")
}

// Limit caps spending over a window. Window is "day", "week", "month" or a
// rolling duration such as "5h".
type Limit struct {
	Window string      `json:"window"`
	Max    toll.Amount `json:"max"`
}

// BudgetWindow parses the window.
func (l Limit) BudgetWindow() (budget.Window, error) {
	switch l.Window {
	case "day":
		return budget.Day, nil
	case "week":
		return budget.Week, nil
	case "month":
		return budget.Month, nil
	}
	d, err := time.ParseDuration(l.Window)
	if err != nil || d < 12*time.Second {
		return budget.Window{}, domain.Invalid("window", `must be "day", "week", "month" or a duration of at least 12s, such as "5h"`)
	}
	return budget.Rolling(d), nil
}

// Budget is the limits of one subject.
type Budget struct {
	Subject   string    `json:"subject"`
	Limits    []Limit   `json:"limits"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Validate checks the budget's fields.
func (b *Budget) Validate() error {
	kind, id, ok := strings.Cut(b.Subject, ":")
	if !ok || id == "" || (kind != SubjectKey && kind != SubjectMember && kind != SubjectProject && kind != SubjectApplication && kind != SubjectResources) {
		return domain.Invalid("subject", `must be "key:<id>", "member:<id>", "application:<id>", "resources:<id>" or "project:<id>"`)
	}
	for i, l := range b.Limits {
		if _, err := l.BudgetWindow(); err != nil {
			return domain.Invalid("limits["+strconv.Itoa(i)+"].window", err.(*domain.FieldError).Msg)
		}
		if l.Max <= 0 {
			return domain.Invalid("limits["+strconv.Itoa(i)+"].max", "must be positive")
		}
	}
	return nil
}

// BudgetLimits converts the limits for toll/budget.
func (b *Budget) BudgetLimits() []budget.Limit {
	out := make([]budget.Limit, 0, len(b.Limits))
	for _, l := range b.Limits {
		w, err := l.BudgetWindow()
		if err == nil {
			out = append(out, budget.Limit{Window: w, Max: l.Max})
		}
	}
	return out
}
