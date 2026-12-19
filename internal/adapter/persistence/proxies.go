package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/upstream"
)

type proxyPO struct {
	ID          uuid.UUID                       `db:"id,pk"`
	Name        string                          `db:"name"`
	URL         string                          `db:"url"`
	Username    string                          `db:"username"`
	Password    string                          `db:"password"`
	Description string                          `db:"description"`
	Check       *cask.JSON[upstream.ProxyCheck] `db:"check_result"`
	CreatedAt   time.Time                       `db:"created_at"`
	UpdatedAt   time.Time                       `db:"updated_at"`
}

func (s *Store) proxyDomain(po proxyPO) (upstream.Proxy, error) {
	password := ""
	if po.Password != "" {
		var err error
		if password, err = s.keys.OpenString(po.Password, po.ID.String()); err != nil {
			return upstream.Proxy{}, errors.Join(errors.New("the password of proxy "+po.Name+" does not decrypt; check secrets.key"), err)
		}
	}
	return upstream.Proxy{ID: po.ID, Name: po.Name, URL: po.URL, Username: po.Username, Password: password, Description: po.Description,
		Check: jsonPtr(po.Check), CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}, nil
}

func (s *Store) proxyRow(p *upstream.Proxy) proxyPO {
	sealed := ""
	if p.Password != "" {
		sealed = s.keys.SealString(p.Password, p.ID.String())
	}
	return proxyPO{ID: p.ID, Name: p.Name, URL: p.URL, Username: p.Username, Password: sealed, Description: p.Description,
		Check: toJSONPtr(p.Check), CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

// Proxies lists the proxies by name, with their passwords.
func (s *Store) Proxies(ctx context.Context) ([]upstream.Proxy, error) {
	rows, err := s.db.List[proxyPO](ctx, "SELECT * FROM proxies ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	out := make([]upstream.Proxy, 0, len(rows))
	for _, po := range rows {
		p, err := s.proxyDomain(po)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Proxy returns a proxy by ID, with its password.
func (s *Store) Proxy(ctx context.Context, id uuid.UUID) (upstream.Proxy, error) {
	po, err := s.proxies.Get(ctx, id)
	if err != nil {
		return upstream.Proxy{}, mapErr(err)
	}
	return s.proxyDomain(po)
}

// CreateProxy inserts p, setting its ID and times.
func (s *Store) CreateProxy(ctx context.Context, p *upstream.Proxy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.ID = uuid.NewV7()
	p.CreatedAt = s.stamp()
	p.UpdatedAt = p.CreatedAt
	po := s.proxyRow(p)
	return mapErr(s.proxies.Insert(ctx, &po))
}

// UpdateProxy writes p.
func (s *Store) UpdateProxy(ctx context.Context, p *upstream.Proxy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.UpdatedAt = s.stamp()
	po := s.proxyRow(p)
	return mapErr(s.proxies.Update(ctx, &po, &po.Name, &po.URL, &po.Username, &po.Password, &po.Description, &po.Check, &po.UpdatedAt))
}

// SetProxyCheck records the result of a test, leaving updated_at alone.
func (s *Store) SetProxyCheck(ctx context.Context, id uuid.UUID, c upstream.ProxyCheck) error {
	_, err := s.proxies.UpdateWhere(ctx, cask.Args{"id": id}, cask.Args{"check_result": cask.JSON[upstream.ProxyCheck]{V: c}})
	return mapErr(err)
}

// ProxyUsers lists the names of the providers that use a proxy.
func (s *Store) ProxyUsers(ctx context.Context, id uuid.UUID) ([]string, error) {
	rows, err := s.db.List[struct {
		Name string `db:"name"`
	}](ctx, "SELECT name FROM providers WHERE proxy_id=@id ORDER BY lower(name)", cask.Args{"id": id})
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name
	}
	return names, err
}

// DeleteProxy deletes a proxy no provider uses.
func (s *Store) DeleteProxy(ctx context.Context, id uuid.UUID) error {
	return s.Tx(ctx, func(ctx context.Context) error {
		users, err := s.ProxyUsers(ctx, id)
		if err != nil {
			return err
		}
		if len(users) > 0 {
			return domain.Violation(fmt.Sprintf("providers use this proxy: %v; choose another for them first", users))
		}
		return mapErr(s.proxies.Delete(ctx, id))
	})
}

// resealProxies seals again the passwords sealed with an old key.
func (s *Store) resealProxies(ctx context.Context) (int, error) {
	rows, err := s.db.List[proxyPO](ctx, "SELECT * FROM proxies WHERE password<>''")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, po := range rows {
		if !s.keys.StaleString(po.Password) {
			continue
		}
		p, err := s.proxyDomain(po)
		if err != nil {
			return n, err
		}
		changed, err := s.proxies.UpdateWhere(ctx, cask.Args{"id": po.ID, "password": po.Password},
			cask.Args{"password": s.keys.SealString(p.Password, po.ID.String())})
		if err != nil {
			return n, err
		}
		n += int(changed)
	}
	return n, nil
}
