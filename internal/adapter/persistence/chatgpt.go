package persistence

import (
	"context"
	"database/sql"
	"encoding/json/v2"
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
	read := func(po credentialPO) (upstream.ChatGPTGrant, error) {
		if po.Disabled {
			return upstream.ChatGPTGrant{}, domain.ErrNotFound
		}
		c, err := s.credentialDomain(po)
		if err != nil {
			return upstream.ChatGPTGrant{}, err
		}
		grant, ok := upstream.ParseChatGPTGrant(c.Secret)
		if !ok || grant.Owner != owner {
			return upstream.ChatGPTGrant{}, domain.ErrNotFound
		}
		return grant, nil
	}
	po, err := s.credentials.Get(ctx, id)
	if err != nil {
		return "", mapErr(err)
	}
	grant, err := read(po)
	if err != nil {
		return "", err
	}
	if time.Until(grant.Expires) > time.Minute {
		return grant.Access, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	renew, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	err = s.db.TxWith(renew, sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context) error {
		current, err := s.db.Get[credentialPO](ctx, "SELECT * FROM provider_credentials WHERE id=@id FOR UPDATE", cask.Args{"id": id})
		if err != nil {
			return mapErr(err)
		}
		grant, err = read(current)
		if err != nil || time.Until(grant.Expires) > time.Minute {
			return err
		}
		grant, err = chatgpt.Refresh(ctx, grant)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(grant)
		if err != nil {
			return err
		}
		current.Secret = s.keys.SealString(string(encoded), id.String())
		return mapErr(s.credentials.Update(ctx, &current, &current.Secret))
	})
	if err != nil {
		return "", err
	}
	return grant.Access, nil
}
