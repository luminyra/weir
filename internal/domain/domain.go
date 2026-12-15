// Package domain holds what weir's aggregates share: the errors their rules
// return, which the admin API maps to HTTP statuses, and name validation.
// The aggregates live in its subpackages: access (members, projects and
// keys), app (applications), upstream (providers, credentials, quotas and
// cooldowns), routing (routes and models), spend (budgets), alert (alert
// endpoints), pool (private pools) and usage (request records).
package domain

import (
	"errors"
	"strings"
)

// Errors of the domain. The admin API maps them to HTTP statuses.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
	ErrInvalid  = errors.New("invalid")
)

// Invalid returns an error matching [ErrInvalid] that names a field.
func Invalid(field, msg string) error { return &FieldError{Field: field, Msg: msg} }

// FieldError reports an invalid field. It matches [ErrInvalid].
type FieldError struct{ Field, Msg string }

func (e *FieldError) Error() string        { return e.Field + ": " + e.Msg }
func (e *FieldError) Is(target error) bool { return target == ErrInvalid }

// ValidateName checks a name: not blank, at most 128 bytes, without
// control characters.
func ValidateName(field, s string) error {
	switch {
	case strings.TrimSpace(s) == "":
		return Invalid(field, "must not be empty")
	case len(s) > 128:
		return Invalid(field, "must be at most 128 bytes")
	case strings.ContainsAny(s, "\x00\r\n\t"):
		return Invalid(field, "must not contain control characters")
	}
	return nil
}
