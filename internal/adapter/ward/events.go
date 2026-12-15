package ward

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/ward/event"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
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
	retry, maxRetry time.Duration
}

// NewConsumer returns a consumer of ward's user events.
func NewConsumer(cfg EventsConfig, sink UserSink, logger *slog.Logger) *Consumer {
	return &Consumer{cfg: cfg, sink: sink, logger: logger, retry: time.Second, maxRetry: 30 * time.Second}
}

// Run connects to NATS, which it keeps trying while NATS is down, and
// consumes until ctx ends.
func (c *Consumer) Run(ctx context.Context) error {
	opts := []nats.Option{
		nats.Name("weir"), nats.MaxReconnects(-1), nats.RetryOnFailedConnect(true),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				c.logger.Warn("disconnected from NATS", slog.Any("error", err))
			}
		}),
	}
	if c.cfg.CredsFile != "" {
		opts = append(opts, nats.UserCredentials(c.cfg.CredsFile))
	}
	nc, err := nats.Connect(c.cfg.URL, opts...)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	return c.consume(ctx, js)
}

// consume subscribes once ward's stream exists, which ward creates when it
// first starts with NATS, then consumes until ctx ends.
func (c *Consumer) consume(ctx context.Context, js jetstream.JetStream) error {
	topic := c.cfg.SubjectPrefix + ".user.>"
	delay := c.retry
	var src *dovenats.Source
	for {
		var err error
		if src, err = dovenats.NewSubscription(dovenats.Config{JS: js, Stream: c.cfg.Stream}, dovenats.Subscription{Topic: topic, Group: c.cfg.Group}); err == nil {
			break
		}
		c.logger.Warn("ward's events not subscribed yet; retrying", slog.String("stream", c.cfg.Stream), slog.String("subject", topic), slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(2*delay, c.maxRetry)
	}
	consumer := wardsdk.NewConsumer(src, events(c.sink), dove.ConsumerConfig{Concurrency: 4, MaxAttempts: 10, Logger: c.logger})
	if err := consumer.Start(ctx); err != nil {
		_ = src.Close()
		return err
	}
	c.logger.Info("consuming ward's events", slog.String("stream", c.cfg.Stream), slog.String("subject", topic), slog.String("group", c.cfg.Group))
	done := make(chan error, 1)
	go func() { done <- consumer.Wait() }()
	select {
	case err := <-done:
		_ = consumer.Close()
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(consumer.Shutdown(stop), consumer.Close())
}
