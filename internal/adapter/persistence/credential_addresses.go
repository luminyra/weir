package persistence

import (
	"context"
	"uuid"

	"github.com/luminyra/cask"

	"github.com/luminyra/weir/internal/application/gateways"
	"github.com/luminyra/weir/internal/domain/upstream"
)

// secretDigest is SQL for what credential_addresses.secret holds of a sealed
// secret. A row counts only while it matches the stored secret, so that one
// written without this table, as an older weir does, is approved for nothing.
func secretDigest(sealed string) string {
	return "encode(sha256(convert_to(" + sealed + ", 'UTF8')), 'hex')"
}

// approveAddress notes that the present credentials of p may be sent to its
// address: it was published with them, or p had it until now. So an edit of
// p takes no credential from a release, and one entered after the edit is
// not sent where p was before.
func (s *Store) approveAddress(ctx context.Context, p upstream.Provider) error {
	address, err := gateways.Address(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `INSERT INTO credential_addresses(credential_id,address,secret)
 SELECT id,@address,`+secretDigest("secret")+` FROM provider_credentials WHERE provider_id=@id
 ON CONFLICT(credential_id,address) DO UPDATE SET secret=excluded.secret`, cask.Args{"id": p.ID, "address": address})
	return err
}

// leaveAddress calls approveAddress for the provider as it is stored, before
// it changes.
func (s *Store) leaveAddress(ctx context.Context, provider uuid.UUID) error {
	po, err := s.db.Get[providerPO](ctx, "SELECT * FROM providers WHERE id=@id FOR UPDATE", cask.Args{"id": provider})
	if err != nil {
		return mapErr(err)
	}
	p := po.domain()
	if p.ProxyID != nil {
		proxy, err := s.proxies.Get(ctx, *p.ProxyID)
		if err != nil {
			return mapErr(err)
		}
		p.ProxyAddress = proxy.URL
	}
	return s.approveAddress(ctx, p)
}

// carryAddresses keeps a credential's addresses when its sealed secret old
// becomes sealed, which is of the same account: sealed again or refreshed.
func (s *Store) carryAddresses(ctx context.Context, credential uuid.UUID, old, sealed string) error {
	_, err := s.db.Exec(ctx, "UPDATE credential_addresses SET secret="+secretDigest("@sealed::text")+" WHERE credential_id=@id AND secret="+secretDigest("@old::text"),
		cask.Args{"id": credential, "old": old, "sealed": sealed})
	return err
}

// credentialAddresses lists the addresses each credential's present secret
// may be sent to.
func (s *Store) credentialAddresses(ctx context.Context) (map[uuid.UUID][]string, error) {
	type row struct {
		Credential uuid.UUID `db:"credential_id"`
		Address    string    `db:"address"`
	}
	rows, err := s.db.List[row](ctx, "SELECT a.credential_id,a.address FROM credential_addresses a JOIN provider_credentials c ON c.id=a.credential_id WHERE a.secret="+secretDigest("c.secret"))
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID][]string, len(rows))
	for _, r := range rows {
		out[r.Credential] = append(out[r.Credential], r.Address)
	}
	return out, nil
}
