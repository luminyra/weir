package alerting

import (
	"context"
	"uuid"

	"github.com/luminyra/hail"
	"github.com/luminyra/hail/bot"

	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/alert"
)

// Endpoints runs the alert endpoint use cases.
type Endpoints struct {
	Repo Repository
	// Sender sends the tests; one without a notifier refuses them.
	Sender  *Sender
	Changes Changes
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
	if err := e.Validate(); err != nil {
		return View{}, "", err
	}
	secret, err := checkSecret(&e)
	if err != nil {
		return View{}, "", err
	}
	if err := s.Repo.CreateAlertEndpoint(ctx, &e); err != nil {
		return View{}, "", err
	}
	s.Changes.Record(ctx, actor, "create", "alert", e.ID.String(), map[string]any{"name": e.Name, "format": e.Format})
	return view(e), secret, nil
}

// Update changes the alert endpoint ref names: events the patch sets are
// replaced, and a new format drops a secret the patch does not set. It
// returns a generated secret as Create does.
func (s *Endpoints) Update(ctx context.Context, actor access.Actor, ref string, patch Patch) (View, string, error) {
	e, err := s.endpoint(ctx, ref)
	if err != nil {
		return View{}, "", err
	}
	present, err := patch.Fields()
	if err != nil {
		return View{}, "", err
	}
	if present["events"] {
		e.Events = nil
	}
	id, created, format := e.ID, e.CreatedAt, e.Format
	if err := patch.Apply(&e); err != nil {
		return View{}, "", err
	}
	e.ID, e.CreatedAt = id, created
	if e.Format != format && !present["secret"] {
		e.Secret = "" // a secret means something else in another format
	}
	if err := e.Validate(); err != nil {
		return View{}, "", err
	}
	secret, err := checkSecret(&e)
	if err != nil {
		return View{}, "", err
	}
	if err := s.Repo.UpdateAlertEndpoint(ctx, &e); err != nil {
		return View{}, "", err
	}
	changes := map[string]any{"name": e.Name}
	for k := range present {
		changes["set_"+k] = true
	}
	s.Changes.Record(ctx, actor, "update", "alert", e.ID.String(), changes)
	return view(e), secret, nil
}

// Delete deletes the alert endpoint ref names.
func (s *Endpoints) Delete(ctx context.Context, actor access.Actor, ref string) error {
	e, err := s.endpoint(ctx, ref)
	if err != nil {
		return err
	}
	if err := s.Repo.DeleteAlertEndpoint(ctx, e.ID); err != nil {
		return err
	}
	s.Changes.Record(ctx, actor, "delete", "alert", e.ID.String(), map[string]any{"name": e.Name})
	return nil
}

// Test sends a test alert to the endpoint ref names at once and says what
// came of it.
func (s *Endpoints) Test(ctx context.Context, ref string) (TestResult, error) {
	e, err := s.endpoint(ctx, ref)
	if err != nil {
		return TestResult{}, err
	}
	if !s.Sender.On() {
		return TestResult{}, domain.Violation("alerts are off (alerts.disabled)")
	}
	if err := s.Sender.Notifier.SendTest(ctx, e); err != nil {
		return TestResult{Error: err.Error()}, nil
	}
	return TestResult{OK: true}, nil
}
