package persistence

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/adapter/chatgpt"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// ChatGPTToken checks current ownership and rotates expired credentials with a
// row lock so multiple replicas cannot consume the same refresh token.
func (s *Store) ChatGPTToken(ctx context.Context, id, owner uuid.UUID) (string, error) {
	return s.LinkedToken(ctx, id, owner, upstream.PresetChatGPT, chatgpt.Refresh)
}

func (s *Store) LinkedToken(ctx context.Context, id, owner uuid.UUID, preset string, refresh func(context.Context, upstream.OAuthGrant) (upstream.OAuthGrant, error)) (string, error) {
	g, err := s.oauthToken(ctx, id, preset, func(g upstream.OAuthGrant) bool { return g.Owner == owner }, time.Minute, refresh)
	return g.Access, err
}

// SharedToken returns the current grant of a shared OAuth credential of a
// preset, such as a Grok subscription's, whichever member linked it,
// refreshing it when it lapses within ahead. xAI rotates refresh tokens,
// so the refresh holds the row lock.
func (s *Store) SharedToken(ctx context.Context, id uuid.UUID, preset string, ahead time.Duration, refresh func(context.Context, upstream.OAuthGrant) (upstream.OAuthGrant, error)) (upstream.OAuthGrant, error) {
	return s.oauthToken(ctx, id, preset, func(upstream.OAuthGrant) bool { return true }, ahead, refresh)
}

func (s *Store) oauthToken(ctx context.Context, id uuid.UUID, preset string, match func(upstream.OAuthGrant) bool, ahead time.Duration, refresh func(context.Context, upstream.OAuthGrant) (upstream.OAuthGrant, error)) (upstream.OAuthGrant, error) {
	read := func(po credentialPO) (upstream.OAuthGrant, error) {
		if po.Disabled {
			return upstream.OAuthGrant{}, domain.ErrNotFound
		}
		c, err := s.credentialDomain(po)
		if err != nil {
			return upstream.OAuthGrant{}, err
		}
		grant, ok := upstream.ParseOAuthGrant(c.Secret)
		if !ok || !match(grant) || grant.ProviderPreset() != preset {
			return upstream.OAuthGrant{}, domain.ErrNotFound
		}
		return grant, nil
	}
	po, err := s.credentials.Get(ctx, id)
	if err != nil {
		return upstream.OAuthGrant{}, mapErr(err)
	}
	grant, err := read(po)
	if err != nil {
		return upstream.OAuthGrant{}, err
	}
	if time.Until(grant.Expires) > ahead {
		return grant, nil
	}
	if err := ctx.Err(); err != nil {
		return upstream.OAuthGrant{}, err
	}
	prev := grant
	// One refresh per credential at a time in this instance; the others
	// wait here, without a connection, then read what it stored.
	lock, _ := s.refreshing.LoadOrStore(id, make(chan struct{}, 1))
	select {
	case lock.(chan struct{}) <- struct{}{}:
		defer func() { <-lock.(chan struct{}) }()
	case <-ctx.Done():
		return upstream.OAuthGrant{}, ctx.Err()
	}
	if po, err := s.credentials.Get(ctx, id); err == nil {
		if g, err := read(po); err == nil && time.Until(g.Expires) > ahead {
			return g, nil
		}
	}
	renew, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	refreshed := false
	err = s.db.TxWith(renew, sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context) error {
		current, err := s.db.Get[credentialPO](ctx, "SELECT * FROM provider_credentials WHERE id=@id FOR UPDATE", cask.Args{"id": id})
		if err != nil {
			return mapErr(err)
		}
		grant, err = read(current)
		if err != nil || time.Until(grant.Expires) > ahead {
			return err
		}
		grant, err = refresh(ctx, grant)
		if err != nil {
			return err
		}
		refreshed = true
		encoded, err := json.Marshal(grant)
		if err != nil {
			return err
		}
		old := current.Secret
		current.Secret = s.keys.SealString(string(encoded), id.String())
		if err := s.credentials.Update(ctx, &current, &current.Secret); err != nil {
			return mapErr(err)
		}
		return s.carryAddresses(ctx, id, old, current.Secret)
	})
	if err != nil && refreshed {
		// The upstream may have rotated the refresh token, which is now
		// lost: the credential needs linking again if the old one fails.
		slog.ErrorContext(ctx, "cannot store a refreshed OAuth token", slog.String("credential", id.String()),
			slog.String("preset", preset), slog.Any("error", err))
	}
	if err != nil {
		// Refreshing early failed for a passing reason: the token still works.
		if _, refused := errors.AsType[*upstream.CredentialError](err); !refused && time.Until(prev.Expires) > 30*time.Second {
			return prev, nil
		}
		return upstream.OAuthGrant{}, err
	}
	return grant, nil
}
