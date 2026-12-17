package persistence

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
)

func (s *Store) SetPassword(ctx context.Context, actor access.Actor, id uuid.UUID, salt, digest []byte) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		// Deleting the old verifier also invalidates all its sessions.
		if _, err := s.db.Exec(ctx, "DELETE FROM console_passwords WHERE member_id=@id", cask.Args{"id": id}); err != nil {
			return err
		}
		res, err := s.db.Exec(ctx, `INSERT INTO console_passwords(member_id,salt,digest)
 SELECT id,@salt,@digest FROM members WHERE id=@id AND ward_user_id=''`, cask.Args{"id": id, "salt": salt, "digest": digest})
		if err != nil {
			return mapErr(err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return domain.ErrNotFound
		}
		return s.Audit(ctx, audit.By(actor, "password", "member", id.String(), nil))
	})
}

func (s *Store) Password(ctx context.Context, name string) (uuid.UUID, []byte, []byte, error) {
	row, err := s.db.Get[struct {
		ID     uuid.UUID `db:"id"`
		Salt   []byte    `db:"salt"`
		Digest []byte    `db:"digest"`
	}](ctx, `SELECT id,salt,digest FROM members JOIN console_passwords ON member_id=id
 WHERE lower(name)=lower(@name) AND NOT disabled AND ward_user_id=''`, cask.Args{"name": name})
	return row.ID, row.Salt, row.Digest, mapErr(err)
}

func (s *Store) StartSession(ctx context.Context, id uuid.UUID, password, token []byte, ttl time.Duration) error {
	if _, err := s.db.Exec(ctx, "DELETE FROM console_sessions WHERE expires_at<=now()"); err != nil {
		return err
	}
	res, err := s.db.Exec(ctx, `INSERT INTO console_sessions(digest, member_id, member_version, expires_at)
 SELECT @token,id,updated_at,@expires FROM members JOIN console_passwords ON member_id=id
 WHERE id=@id AND digest=@password AND NOT disabled AND ward_user_id=''`, cask.Args{"token": token, "id": id, "password": password, "expires": s.stamp().Add(ttl)})
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) SessionMember(ctx context.Context, token []byte) (access.Member, error) {
	row, err := s.db.Get[memberPO](ctx, `SELECT m.* FROM members m JOIN console_sessions s ON m.id=s.member_id
 WHERE s.digest=@token AND s.expires_at>now() AND m.updated_at=s.member_version AND NOT m.disabled AND m.ward_user_id=''`, cask.Args{"token": token})
	return row.domain(), mapErr(err)
}

func (s *Store) EndSession(ctx context.Context, token []byte) error {
	_, err := s.db.Exec(ctx, "DELETE FROM console_sessions WHERE digest=@token", cask.Args{"token": token})
	return err
}
