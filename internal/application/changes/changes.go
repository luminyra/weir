// Package changes records administrative changes and spreads them: each
// one is written to the audit log, the other instances are told to reload
// and this one reloads at once.
//
// # Commands on writ
//
// Every admin change is a command of github.com/luminyra/writ, in a file
// of its own: an input with a Validate method and a handler that loads,
// changes and saves through the repository, then calls [Raise] with the
// change it made. The command is built once, with its layers outermost
// first, as [Layers] returns them:
//
//	writ.NewCommand("members.UpdateMember", handler, changes.Layers(outer, s.Commit(), true, forget)...)
//
//	otelwrit.Middleware(ins), writ.Log(logger) // outer: trace, measure, log
//	changes.Refusals()                         // domain refusals log as refusals
//	changes.AdminOnly()                        // the input's actor must be an admin
//	forget                                     // per use case, after the commit
//	writ.Validate()                            // the input's Validate, before any I/O
//	s.Commit()                                 // transaction, audit, notify, reload
//
// [Service.Commit] runs the rest of the chain in one transaction of the
// store and writes an audit entry for each [Change] the handler raised in
// that transaction, so a change and its audit entry commit or roll back
// together. Once committed, it notifies the other instances and reloads
// this one. A transaction that fails to serialize runs the handler again,
// so a handler loads what it changes inside the call, and an input that
// carries a function, such as an edit, must allow it to run twice.
// [After] runs code once a command has committed; work whose result the
// caller needs, such as an alert about what changed, runs after the
// command returns.
//
// What is not a command calls [Service.Record] after its change, which
// audits outside the change's transaction and only logs a failure: an
// admin's catalog sync, which fetches the public catalogs over the network
// and stores them as it goes.
package changes

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

// Store writes the audit log and notifies the other instances.
// *persistence.Store implements it.
type Store interface {
	Audit(ctx context.Context, e audit.Entry) error
	Notify(ctx context.Context) error
	// Tx runs fn in a transaction that the repositories join through ctx.
	Tx(ctx context.Context, fn func(context.Context) error) error
}

// Service records and spreads changes.
type Service struct {
	Store Store
	// Reload applies the database configuration in this process; nil
	// leaves it to the notification.
	Reload func(context.Context) error
	Logger *slog.Logger
}

func (s *Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.Default()
	}
	return s.Logger
}

// Record audits a change an actor made and spreads it. A failure is
// logged, not returned: the change itself is done.
func (s *Service) Record(ctx context.Context, actor access.Actor, action, resource, id string, detail map[string]any) {
	if err := s.Store.Audit(ctx, audit.By(actor, action, resource, id, detail)); err != nil {
		s.logger().ErrorContext(ctx, "cannot write the audit log", slog.Any("error", err))
	}
	s.spread(ctx)
}

// Spread tells the other instances to reload and reloads this one,
// returning the reload's error. A failed notification is only logged:
// the others catch up on their next refresh.
func (s *Service) Spread(ctx context.Context) error {
	if err := s.Store.Notify(ctx); err != nil {
		s.logger().WarnContext(ctx, "cannot notify other instances", slog.Any("error", err))
	}
	if s.Reload == nil {
		return nil
	}
	return s.Reload(ctx)
}

// spread spreads a committed change, logging a failed reload.
func (s *Service) spread(ctx context.Context) {
	if err := s.Spread(ctx); err != nil {
		s.logger().ErrorContext(ctx, "reload after a change failed", slog.Any("error", err))
	}
}

// Change is what a command did to a resource, raised with [Raise]. It is
// a writ event whose aggregate is the resource's ID; [Service.Commit]
// audits it in the command's transaction.
type Change struct {
	writ.EventMeta
	Actor    access.Actor
	Action   string
	Resource string
	Detail   map[string]any
}

// Entry returns the audit entry of the change.
func (c *Change) Entry() audit.Entry {
	return audit.By(c.Actor, c.Action, c.Resource, c.Aggregate, c.Detail)
}

// Raise reports a change the command in ctx made, such as ("update",
// "member", id), for [Service.Commit] to audit. Outside a command built
// with Commit it does nothing.
func Raise(ctx context.Context, actor access.Actor, action, resource, id string, detail map[string]any) {
	writ.Raise(ctx, &Change{Name: resource + "." + action, Aggregate: id, At: time.Now(),
		Actor: actor, Action: action, Resource: resource, Detail: detail})
}

// Commit returns the transaction layer of an admin command. It runs the
// rest of the chain in a transaction of the store and, when the handler
// succeeds, writes the audit entry of each [Change] it raised in the same
// transaction: an audit entry that cannot be written rolls the change
// back. After the commit it spreads the change, logging a failure, since
// the change is done.
func (s *Service) Commit() writ.Middleware {
	return func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		changed := false
		err := s.Store.Tx(ctx, func(ctx context.Context) error {
			changed = false // a retried transaction starts over
			var c writ.Collector
			if err := next(writ.Collect(ctx, &c)); err != nil {
				return err
			}
			for _, e := range c.Take() {
				if ch, ok := e.(*Change); ok {
					if err := s.Store.Audit(ctx, ch.Entry()); err != nil {
						return err
					}
					changed = true
				}
			}
			return nil
		})
		if err == nil && changed {
			s.spread(ctx)
		}
		return err
	}
}

// Actor is the input of a command that an actor makes. Embed it in the
// input; [AdminOnly] reads it.
type Actor struct{ By access.Actor }

// Acting returns who makes the change.
func (a Actor) Acting() access.Actor { return a.By }

// AdminOnly refuses, with [writ.ErrForbidden], a command whose input does
// not name an admin actor. Inputs name it by embedding [Actor].
func AdminOnly() writ.Middleware {
	return func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		in, ok := call.Input.(interface{ Acting() access.Actor })
		if !ok || !in.Acting().Admin {
			return writ.ErrForbidden
		}
		return next(ctx)
	}
}

// Refusals gives the domain's refusals (not found, conflict, invalid) the
// HTTP status that writ.Log and otelwrit read, so that they are logged as
// the caller's doing rather than as failures. The errors still match what
// they matched, and read the same.
func Refusals() writ.Middleware {
	return func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		err := next(ctx)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, domain.ErrNotFound):
			return refusal{err, 404}
		case errors.Is(err, domain.ErrConflict):
			return refusal{err, 409}
		case errors.Is(err, domain.ErrInvalid):
			return refusal{err, 400}
		}
		return err
	}
}

// refusal is a domain error with an HTTP status.
type refusal struct {
	err    error
	status int
}

func (r refusal) Error() string   { return r.err.Error() }
func (r refusal) Unwrap() error   { return r.err }
func (r refusal) HTTPStatus() int { return r.status }

// Layers returns the layers of a command, outermost first: outer (such as
// otelwrit's middleware and writ.Log), [Refusals], [AdminOnly] when admin
// is set, extra, writ.Validate and commit, the transaction layer that
// [Service.Commit] returns. Layers in extra run around the committed
// transaction, so [After] there sees the change committed.
func Layers(outer []writ.Layer, commit writ.Middleware, admin bool, extra ...writ.Layer) []writ.Layer {
	l := make([]writ.Layer, 0, len(outer)+len(extra)+4)
	l = append(l, outer...)
	l = append(l, Refusals())
	if admin {
		l = append(l, AdminOnly())
	}
	l = append(l, extra...)
	return append(l, writ.Validate(), commit)
}

// After returns a layer that calls fn once the rest of the chain has
// succeeded, such as to clear a cache after a change committed.
func After(fn func(ctx context.Context)) writ.Middleware {
	return func(ctx context.Context, _ writ.Call, next func(context.Context) error) error {
		if err := next(ctx); err != nil {
			return err
		}
		fn(ctx)
		return nil
	}
}
