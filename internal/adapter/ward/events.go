package ward

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/luminyra/weir/internal/domain/access"
)

// UserSink takes in what ward tells of its users.
type UserSink interface {
	UserChanged(ctx context.Context, u access.ExternalUser) error
}

// events hands ward's user events to sink.
func events(sink UserSink) wardsdk.Events {
	return wardsdk.Events{User: func(ctx context.Context, m event.Message[event.UserData]) error {
		u := m.Data.User
		if u.UserID == "" {
			return nil
		}
		name := u.Username
		if name == "" {
			name = u.Email
		}
		return sink.UserChanged(ctx, access.ExternalUser{
			AppID: m.Data.AppID, UserID: u.UserID, Email: u.Email, Name: name,
			Disabled: u.Disabled, Deleted: m.Type == event.UserDeleted,
		})
	}}
}

// WebhookConfig is how ward signs the webhooks it sends weir.
type WebhookConfig struct {
	// Secrets verify the webhooks of every app; AppSecrets those of one.
	Secrets    []string
	AppSecrets map[string][]string
}

// Webhook returns the handler of ward's webhooks, which hands the user
// events to sink.
func Webhook(cfg WebhookConfig, sink UserSink, logger *slog.Logger) (http.Handler, error) {
	return wardsdk.Webhook{Events: events(sink), Secrets: cfg.Secrets, AppSecrets: cfg.AppSecrets, Logger: logger}.Handler()
}

// EventsConfig is where ward publishes its events on NATS.
type EventsConfig struct {
	// Stream is ward's JetStream stream, SubjectPrefix the prefix of its
	// subjects, and Group the durable consumer weir's replicas share.
	Stream, SubjectPrefix, Group string
}

// NewConsumer returns a consumer that hands ward's user events, from NATS,
// to sink, once across replicas. It waits for ward's stream, which ward
// creates when it first starts with NATS, and subscribes again when the
// stream was made anew. The middleware wraps the handling of each event,
// outermost first.
func NewConsumer(js jetstream.JetStream, cfg EventsConfig, sink UserSink, logger *slog.Logger, middleware ...dove.Middleware) (*dove.Consumer, error) {
	src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "user.>"), Group: cfg.Group}, dovenats.SubscriberOptions{Logger: logger})
	if err != nil {
		return nil, err
	}
	return wardsdk.NewConsumer(src, events(sink), dove.ConsumerConfig{
		Concurrency: 4, Middleware: middleware, Logger: logger,
		// An event is never given up while its handling fails, such as
		// through an outage of the database: a lost one would leave the keys
		// of a disabled user working. One that does not decode is dropped.
		MaxAttempts: math.MaxInt32, Backoff: resil.Retry{Delay: time.Second, MaxDelay: 5 * time.Minute, Jitter: 0.2},
	}), nil
}
