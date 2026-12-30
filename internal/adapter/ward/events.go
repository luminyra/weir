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
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/luminyra/weir/internal/domain/access"
)

// UserSink takes in what ward tells of its users and machines.
type UserSink interface {
	UserChanged(ctx context.Context, u access.ExternalUser) error
}

// AppGone handles ward's event of a deleted app.
type AppGone func(ctx context.Context, m event.Message[event.AppData]) error

// events hands ward's user and machine events to sink, and those of deleted apps
// to gone. A machine signs in as a user does, and may have a member and keys.
func events(sink UserSink, gone AppGone) wardsdk.Events {
	return wardsdk.Events{App: gone, Machine: func(ctx context.Context, m event.Message[event.MachineData]) error {
		d := m.Data.Machine
		if d.MachineID == "" {
			return nil
		}
		return sink.UserChanged(ctx, access.ExternalUser{
			AppID: m.Data.AppID, UserID: d.MachineID, Name: d.DisplayName, Disabled: d.Disabled, Deleted: m.Type == event.MachineDeleted,
		})
	}, User: func(ctx context.Context, m event.Message[event.UserData]) error {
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

// Webhook returns the handler of ward's webhooks, which hands the user and
// machine events to sink and those of deleted apps to gone.
func Webhook(cfg WebhookConfig, sink UserSink, gone AppGone, logger *slog.Logger) (http.Handler, error) {
	return wardsdk.Webhook{Events: events(sink, gone), Secrets: cfg.Secrets, AppSecrets: cfg.AppSecrets, Logger: logger}.Handler()
}

// EventsConfig is where ward publishes its events on NATS.
type EventsConfig struct {
	// Stream is ward's JetStream stream, SubjectPrefix the prefix of its
	// subjects, and Group the durable consumer weir's replicas share.
	Stream, SubjectPrefix, Group string
}

// NewConsumers returns the consumers that hand ward's user and machine events,
// from NATS, to sink, and those of deleted apps to gone, once across replicas. They wait for ward's stream, which ward
// creates when it first starts with NATS, and subscribe again when the
// stream was made anew. The middleware wraps the handling of each event,
// outermost first.
func NewConsumers(js jetstream.JetStream, cfg EventsConfig, sink UserSink, gone AppGone, logger *slog.Logger, middleware ...dove.Middleware) (users, machines, deleted *dove.Consumer, err error) {
	if users, err = newConsumer(js, cfg, "user.>", cfg.Group, events(sink, nil), logger, middleware); err != nil {
		return nil, nil, nil, err
	}
	if machines, err = newConsumer(js, cfg, "machine.>", cfg.Group+"-machines", events(sink, nil), logger, middleware); err != nil {
		return nil, nil, nil, err
	}
	deleted, err = newConsumer(js, cfg, "app.>", cfg.Group+"-apps", events(sink, gone), logger, middleware)
	return users, machines, deleted, err
}

func newConsumer(js jetstream.JetStream, cfg EventsConfig, types, group string, told wardsdk.Events, logger *slog.Logger, middleware []dove.Middleware) (*dove.Consumer, error) {
	src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", types), Group: group}, dovenats.SubscriberOptions{Logger: logger})
	if err != nil {
		return nil, err
	}
	return wardsdk.NewConsumer(src, told, dove.ConsumerConfig{
		// The many members of an app take a while. What a timeout cuts short goes
		// on with the next delivery.
		HandlerTimeout: 5 * time.Minute,
		Concurrency:    4, Middleware: middleware, Logger: logger,
		// An event is never given up while its handling fails, such as
		// through an outage of the database: a lost one would leave the keys
		// of a disabled user working. One that does not decode is dropped.
		MaxAttempts: math.MaxInt32, Backoff: resil.Retry{Delay: time.Second, MaxDelay: 5 * time.Minute, Jitter: 0.2},
	}), nil
}
