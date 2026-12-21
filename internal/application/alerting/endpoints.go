package alerting

import (
	"context"
	"sync"
	"uuid"

	"github.com/luminyra/hail"
	"github.com/luminyra/hail/bot"
	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
)

// Endpoints runs the alert endpoint use cases. Each change is a writ
// command in a file of its own (create_endpoint.go, ...), built once in
// the layers that package changes describes, so that a change and its
// audit entry commit in one transaction.
type Endpoints struct {
	Repo Repository
	// Sender sends the tests; one without a notifier refuses them.
	Sender  *Sender
	Changes Changes
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  struct {
		create writ.Command[CreateEndpoint, Saved]
		update writ.Command[UpdateEndpoint, Saved]
		delete writ.Command[DeleteEndpoint, struct{}]
	}
}

func (s *Endpoints) commands() *Endpoints {
	s.once.Do(func() {
		layers := changes.Layers(s.Layers, s.Changes.Commit(), true)
		s.cmd.create = writ.NewCommand("alerting.CreateEndpoint", createEndpoint{s}, layers...)
		s.cmd.update = writ.NewCommand("alerting.UpdateEndpoint", updateEndpoint{s}, layers...)
		s.cmd.delete = writ.NewCommand("alerting.DeleteEndpoint", deleteEndpoint{s}, layers...)
	})
	return s
}

// Saved is an endpoint a command wrote and the secret it generated for
// it, which is shown once; empty when it generated none.
type Saved struct {
	Endpoint alert.Endpoint
	Secret   string
}

// View is an alert endpoint as the API shows it: the URL without its
// path and query, which often carry a bot's credential, and never the
// secret.
type View struct {
	alert.Endpoint
	HasSecret bool `json:"has_secret"`
}

func view(e alert.Endpoint) View {
	v := View{Endpoint: e, HasSecret: e.Secret != ""}
	v.Secret = ""
	v.URL = bot.Redact(e.URL)
	return v
}

// TestResult is what came of a test alert.
type TestResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// List lists alert endpoints by name.
func (s *Endpoints) List(ctx context.Context, q page.Query) (page.Page[View], error) {
	list, err := s.Repo.AlertEndpointsPage(ctx, q)
	if err != nil {
		return page.Page[View]{}, err
	}
	return page.Map(list, view), nil
}

// endpoint returns an endpoint by ID or name.
func (s *Endpoints) endpoint(ctx context.Context, ref string) (alert.Endpoint, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.AlertEndpoint(ctx, id)
	}
	return s.Repo.AlertEndpointByName(ctx, ref)
}

// Get returns an alert endpoint by ID or name.
func (s *Endpoints) Get(ctx context.Context, ref string) (View, error) {
	e, err := s.endpoint(ctx, ref)
	if err != nil {
		return View{}, err
	}
	return view(e), nil
}

// checkSecret generates the secret of a standard endpoint that has none,
// and returns it so that it is shown once.
func checkSecret(e *alert.Endpoint) (string, error) {
	if e.Format != alert.FormatStandard {
		return "", nil
	}
	if e.Secret == "" {
		e.Secret = hail.NewSecret().Encode()
		return e.Secret, nil
	}
	if _, err := hail.ParseSecret(e.Secret); err != nil {
		return "", domain.Invalid("secret", "must be a Standard Webhooks secret, whsec_ and base64")
	}
	return "", nil
}

// Create adds an alert endpoint. It returns the secret it generated for
// a standard endpoint without one, which is shown once.
func (s *Endpoints) Create(ctx context.Context, actor access.Actor, e alert.Endpoint) (View, string, error) {
	return saved(s.commands().cmd.create.Handle(ctx, CreateEndpoint{By: actor, Endpoint: e}))
}

// Update changes the alert endpoint ref names: events the patch sets are
// replaced, and a new format drops a secret the patch does not set. It
// returns a generated secret as Create does.
func (s *Endpoints) Update(ctx context.Context, actor access.Actor, ref string, patch Patch) (View, string, error) {
	return saved(s.commands().cmd.update.Handle(ctx, UpdateEndpoint{By: actor, Ref: ref, Patch: patch}))
}

func saved(out Saved, err error) (View, string, error) {
	if err != nil {
		return View{}, "", err
	}
	return view(out.Endpoint), out.Secret, nil
}

// Delete deletes the alert endpoint ref names.
func (s *Endpoints) Delete(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().cmd.delete.Handle(ctx, DeleteEndpoint{By: actor, Ref: ref})
	return err
}

// Test sends a test alert to the endpoint ref names at once and says what
// came of it. A disabled endpoint is tested too: a manual test is not an
// alert, and it checks an endpoint before it is enabled.
func (s *Endpoints) Test(ctx context.Context, ref string) (TestResult, error) {
	e, err := s.endpoint(ctx, ref)
	if err != nil {
		return TestResult{}, err
	}
	if !s.Sender.On() {
		return TestResult{}, domain.Violation("alerts are off (alerts.enabled is false)")
	}
	if err := s.Sender.Notifier.SendTest(ctx, e); err != nil {
		return TestResult{Error: err.Error()}, nil
	}
	return TestResult{OK: true}, nil
}
