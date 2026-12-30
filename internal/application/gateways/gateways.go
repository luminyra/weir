// Package gateways publishes routing snapshots and controls independent gateways.
package gateways

import (
	"context"
	"strconv"
	"time"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/domain"
)

type Status struct {
	Mode     string    `json:"mode"`
	Revision int64     `json:"revision"`
	Draft    string    `json:"draft"`
	Changes  Changes   `json:"changes"`
	Releases []Release `json:"releases"`
	Nodes    []Node    `json:"nodes"`
}

type Release struct {
	Revision  int64     `json:"revision" db:"revision"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	Source    int64     `json:"source" db:"source"`
	Routes    int       `json:"routes" db:"routes"`
	Providers int       `json:"providers" db:"providers"`
}

type Node struct {
	ID           string    `json:"id" db:"id"`
	Version      string    `json:"version" db:"version"`
	Revision     int64     `json:"revision" db:"revision"`
	Online       bool      `json:"online" db:"online"`
	Draining     bool      `json:"draining" db:"draining"`
	AppliedDrain bool      `json:"applied_drain" db:"applied_drain"`
	Inflight     int64     `json:"inflight" db:"inflight"`
	Requests     int64     `json:"requests" db:"requests"`
	SeenAt       time.Time `json:"seen_at" db:"seen_at"`
	// Error says that the node is degraded, and Reason why: it serves an
	// older configuration than the database's, or leaves part of it out.
	Error  bool   `json:"error" db:"error"`
	Reason string `json:"reason,omitempty" db:"reason"`
	// ReleaseSchema is the newest release schema the node reads.
	ReleaseSchema int `json:"release_schema" db:"release_schema"`
}

type Repository interface {
	Gateways(context.Context) (Status, error)
	ReleaseGateway(ctx context.Context, revision, source int64, draft string) error
	DrainGateway(ctx context.Context, id string, draining bool) error
}

type Service struct {
	Repository
	Release writ.Command[ReleaseInput, struct{}]
	Drain   writ.Command[DrainInput, struct{}]
}

type ReleaseInput struct {
	changes.Actor
	Revision, Source int64
	Draft            string
}

func (in ReleaseInput) Validate() error {
	if in.Revision < 0 || in.Source < 0 || (in.Source != 0 && in.Source >= in.Revision) {
		return domain.Invalid("revision", "expected a nonnegative revision and an earlier rollback source")
	}
	if (in.Source == 0) != (in.Draft != "") {
		return domain.Invalid("draft", "supply the draft only when publishing")
	}
	return nil
}

type DrainInput struct {
	changes.Actor
	ID       string
	Draining bool
}

func (in DrainInput) Validate() error {
	if in.ID == "" {
		return domain.Invalid("id", "required")
	}
	return nil
}

func New(repo Repository, ch *changes.Service, outer []writ.Layer) *Service {
	layers := changes.Layers(outer, ch.Commit(), true)
	release := writ.Func[ReleaseInput, struct{}](func(ctx context.Context, in ReleaseInput) (struct{}, error) {
		if err := repo.ReleaseGateway(ctx, in.Revision, in.Source, in.Draft); err != nil {
			return struct{}{}, err
		}
		action := "publish"
		if in.Source != 0 {
			action = "rollback"
		}
		changes.Raise(ctx, in.By, action, "gateway_release", strconv.FormatInt(in.Revision+1, 10), map[string]any{"source": in.Source})
		return struct{}{}, nil
	})
	drain := writ.Func[DrainInput, struct{}](func(ctx context.Context, in DrainInput) (struct{}, error) {
		if err := repo.DrainGateway(ctx, in.ID, in.Draining); err != nil {
			return struct{}{}, err
		}
		action := "resume"
		if in.Draining {
			action = "drain"
		}
		changes.Raise(ctx, in.By, action, "gateway_node", in.ID, nil)
		return struct{}{}, nil
	})
	return &Service{repo, writ.NewCommand("gateways.Release", release, layers...), writ.NewCommand("gateways.Drain", drain, layers...)}
}
