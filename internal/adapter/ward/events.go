package ward

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/nats-io/nats.go"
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
	// URL is the NATS server and CredsFile its credentials, if any.
	URL, CredsFile string
	// Stream is ward's JetStream stream, SubjectPrefix the prefix of its
	// subjects, and Group the durable consumer weir's replicas share.
	Stream, SubjectPrefix, Group string
}

// Consumer consumes ward's user events over NATS, once across replicas.
type Consumer struct {
	cfg             EventsConfig
	sink            UserSink
	logger          *slog.Logger
	middleware      []dove.Middleware
	retry, maxRetry time.Duration
	// session consumes over one connection.
	session func(context.Context, *nats.Conn) error
}

// NewConsumer returns a consumer of ward's user events. The middleware wraps the handling of each event, outermost first.
func NewConsumer(cfg EventsConfig, sink UserSink, logger *slog.Logger, middleware ...dove.Middleware) *Consumer {
	c := &Consumer{cfg: cfg, sink: sink, logger: logger, middleware: middleware, retry: time.Second, maxRetry: 30 * time.Second}
	c.session = c.consume
	return c
}

// Run connects to NATS and consumes until ctx ends. It keeps trying while
// NATS is down, and starts over when the consumer stops, such as when NATS
// refuses the credentials for a time or ward's stream was made anew: the
// gateway serves on without the events. It only fails when the connection
// is misconfigured from the start.
func (c *Consumer) Run(ctx context.Context) error {
	nc, err := c.connect()
	if err != nil {
		return err
	}
	delay := c.retry
	for {
		started := time.Now()
		if err == nil {
			err = c.session(ctx, nc)
			nc.Close()
		}
		if ctx.Err() != nil {
			return err
		}
		if time.Since(started) > c.maxRetry {
			delay = c.retry // It worked for a while.
		}
		c.logger.Error("ward's events not consumed; starting over", slog.Duration("wait", delay), slog.Any("error", err))
		if !wait(ctx, delay) {
			return nil
		}
		delay = min(2*delay, c.maxRetry)
		nc, err = c.connect()
	}
}

func (c *Consumer) connect() (*nats.Conn, error) {
	nc, err := dovenats.Connect(dovenats.Connection{URL: c.cfg.URL, CredsFile: c.cfg.CredsFile}, dovenats.ConnectOptions{Name: "weir", Logger: c.logger, Retry: true})
	if err != nil {
		return nil, fmt.Errorf("nats: %w", err)
	}
	return nc, nil
}

// wait reports whether d passed before ctx ended.
func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// consume subscribes once ward's stream exists, which ward creates when it
// first starts with NATS, then consumes until ctx ends, the connection
// closes or the consumer stops.
func (c *Consumer) consume(ctx context.Context, nc *nats.Conn) error {
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	topic := c.cfg.SubjectPrefix + ".user.>"
	delay := c.retry
	var src *dovenats.Source
	for {
		if src, err = dovenats.NewSubscription(dovenats.Config{JS: js, Stream: c.cfg.Stream}, dovenats.Subscription{Topic: topic, Group: c.cfg.Group}); err == nil {
			break
		}
		if nc.IsClosed() {
			return err
		}
		c.logger.Warn("ward's events not subscribed yet; retrying", slog.String("stream", c.cfg.Stream), slog.String("subject", topic), slog.Any("error", err))
		if !wait(ctx, delay) {
			return nil
		}
		delay = min(2*delay, c.maxRetry)
	}
	consumer := wardsdk.NewConsumer(src, events(c.sink), dove.ConsumerConfig{
		Concurrency: 4, Middleware: c.middleware, Logger: c.logger,
		// An event is never given up while its handling fails, such as
		// through an outage of the database: a lost one would leave the keys
		// of a disabled user working. One that is not JSON is dropped.
		MaxAttempts: math.MaxInt32, Backoff: resil.Retry{Delay: c.retry, MaxDelay: 5 * time.Minute, Jitter: 0.2},
	})
	if err := consumer.Start(ctx); err != nil {
		_ = src.Close()
		return err
	}
	c.logger.Info("consuming ward's events", slog.String("stream", c.cfg.Stream), slog.String("subject", topic), slog.String("group", c.cfg.Group))
	done := make(chan error, 1)
	go func() { done <- consumer.Wait() }()
	select {
	case err := <-done:
		return errors.Join(cmp.Or(err, errStopped), consumer.Close())
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(consumer.Shutdown(stop), consumer.Close())
}

var errStopped = errors.New("the consumer stopped")
