// Package persistence keeps weir's data in PostgreSQL with cask: members,
// projects, keys, providers, routes, model prices, budgets, usage logs and
// the audit log. Provider credentials are sealed before they are written.
package persistence

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/audit"
	"github.com/luminyra/weir/internal/domain/rewrite"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/spend"
	"github.com/luminyra/weir/internal/domain/upstream"

	"github.com/luminyra/cask"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/toll"
	"github.com/luminyra/weir/internal/adapter/persistence/migrations"
	"github.com/luminyra/weir/internal/domain/app"
)

// Channel is the PostgreSQL notification channel that tells every weir
// instance to reload its configuration.
const Channel = "weir_config"

// Store reads and writes weir's tables.
type Store struct {
	db   *cask.DB
	keys *safe.Keyring
	now  func() time.Time

	members      *cask.Table[memberPO]
	projects     *cask.Table[projectPO]
	applications *cask.Table[applicationPO]
	apiKeys      *cask.Table[keyPO]
	providers    *cask.Table[providerPO]
	credentials  *cask.Table[credentialPO]
	routes       *cask.Table[routePO]
	models       *cask.Table[modelPO]
	budgets      *cask.Table[budgetPO]
	usage        *cask.Table[usagePO]
	audit        *cask.Table[auditPO]
	alerts       *cask.Table[alertEndpointPO]
}

// New returns a store on db that seals credentials with keys.
func New(db *cask.DB, keys *safe.Keyring) *Store {
	return &Store{
		db: db, keys: keys, now: time.Now,
		members:      db.Table[memberPO]("members"),
		projects:     db.Table[projectPO]("projects"),
		applications: db.Table[applicationPO]("applications"),
		apiKeys:      db.Table[keyPO]("keys"),
		providers:    db.Table[providerPO]("providers"),
		credentials:  db.Table[credentialPO]("provider_credentials"),
		routes:       db.Table[routePO]("routes"),
		models:       db.Table[modelPO]("models"),
		budgets:      db.Table[budgetPO]("budgets"),
		usage:        db.Table[usagePO]("usage_logs"),
		audit:        db.Table[auditPO]("audit_log"),
		alerts:       db.Table[alertEndpointPO]("alert_endpoints"),
	}
}

// DB returns the underlying database.
func (s *Store) DB() *cask.DB { return s.db }

// Migrate applies weir's schema.
func (s *Store) Migrate(ctx context.Context) error { return s.db.Migrate(ctx, migrations.FS) }

// Notify tells every instance listening on [Channel] to reload. Within a
// transaction it is sent when the transaction commits.
func (s *Store) Notify(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "SELECT pg_notify('"+Channel+"', '')")
	return err
}

// Tx runs fn in a transaction.
func (s *Store) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

func (s *Store) stamp() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// mapErr turns cask's errors into the domain's.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, cask.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, cask.ErrConflict):
		return domain.ErrConflict
	}
	return err
}

// --- members ---

type memberPO struct {
	ID         uuid.UUID `db:"id,pk"`
	Name       string    `db:"name"`
	Email      string    `db:"email"`
	Role       string    `db:"role"`
	Disabled   bool      `db:"disabled"`
	WardAppID  string    `db:"ward_app_id"`
	WardUserID string    `db:"ward_user_id"`
	CreatedAt  time.Time `db:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"`
}

func (po memberPO) domain() access.Member {
	return access.Member{ID: po.ID, Name: po.Name, Email: po.Email, Role: access.Role(po.Role), Disabled: po.Disabled,
		WardAppID: po.WardAppID, WardUserID: po.WardUserID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

func memberRow(m *access.Member) memberPO {
	return memberPO{ID: m.ID, Name: m.Name, Email: m.Email, Role: string(m.Role), Disabled: m.Disabled,
		WardAppID: m.WardAppID, WardUserID: m.WardUserID, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// Members lists the members by name.
func (s *Store) Members(ctx context.Context) ([]access.Member, error) {
	rows, err := s.db.List[memberPO](ctx, "SELECT * FROM members ORDER BY lower(name)")
	return mapRows(rows, memberPO.domain), err
}

// Member returns a member by ID.
func (s *Store) Member(ctx context.Context, id uuid.UUID) (access.Member, error) {
	po, err := s.members.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// MemberByName returns a member by name, ignoring case.
func (s *Store) MemberByName(ctx context.Context, name string) (access.Member, error) {
	po, err := s.db.Get[memberPO](ctx, "SELECT * FROM members WHERE lower(name) = lower(@name)", cask.Args{"name": name})
	return po.domain(), mapErr(err)
}

// MemberByWard returns the member of a ward user.
func (s *Store) MemberByWard(ctx context.Context, appID, userID string) (access.Member, error) {
	po, err := s.db.Get[memberPO](ctx, "SELECT * FROM members WHERE ward_app_id = @app AND ward_user_id = @user AND ward_user_id <> ''", cask.Args{"app": appID, "user": userID})
	return po.domain(), mapErr(err)
}

// DisableMember turns a member off and revokes their usable keys at t,
// with the audit entry and a new revision, and returns the revoked keys.
func (s *Store) DisableMember(ctx context.Context, id uuid.UUID, t time.Time, e audit.Entry) ([]string, error) {
	var ids []string
	err := s.Tx(ctx, func(ctx context.Context) error {
		stamp := t.UTC().Truncate(time.Microsecond)
		res, err := s.db.Exec(ctx, "UPDATE members SET disabled = true, updated_at = @t WHERE id = @id", cask.Args{"id": id, "t": stamp})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return domain.ErrNotFound
		}
		rows, err := s.db.List[struct {
			ID string `db:"id"`
		}](ctx, "UPDATE keys SET revoked_at = @t WHERE member_id = @id AND revoked_at IS NULL RETURNING id", cask.Args{"id": id, "t": stamp})
		if err != nil {
			return err
		}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		rev, err := s.revise(ctx)
		if err != nil {
			return err
		}
		if e.Detail == nil {
			e.Detail = map[string]any{}
		}
		e.Detail["revision"], e.Detail["keys_revoked"] = rev, ids
		return s.Audit(ctx, e)
	})
	return ids, err
}

// CreateMember inserts m, setting its ID and times.
func (s *Store) CreateMember(ctx context.Context, m *access.Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.ID = uuid.NewV7()
	m.CreatedAt = s.stamp()
	m.UpdatedAt = m.CreatedAt
	po := memberRow(m)
	return mapErr(s.members.Insert(ctx, &po))
}

// UpdateMember writes m.
func (s *Store) UpdateMember(ctx context.Context, m *access.Member) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.UpdatedAt = s.stamp()
	po := memberRow(m)
	return mapErr(s.members.Update(ctx, &po, &po.Name, &po.Email, &po.Role, &po.Disabled, &po.WardAppID, &po.WardUserID, &po.UpdatedAt))
}

// DeleteMember deletes a member and its keys.
func (s *Store) DeleteMember(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.members.Delete(ctx, id))
}

// CountAdmins counts the enabled admin members.
func (s *Store) CountAdmins(ctx context.Context) (int64, error) {
	return s.members.Count(ctx, cask.Args{"role": string(access.RoleAdmin), "disabled": false})
}

// --- projects ---

type projectPO struct {
	ID                 uuid.UUID `db:"id,pk"`
	Name               string    `db:"name"`
	Description        string    `db:"description"`
	WardOrganizationID string    `db:"ward_organization_id"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
}

func (po projectPO) domain() access.Project {
	return access.Project{ID: po.ID, Name: po.Name, Description: po.Description, WardOrganizationID: po.WardOrganizationID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

// ProjectByWard returns the project of a ward organization.
func (s *Store) ProjectByWard(ctx context.Context, organizationID string) (access.Project, error) {
	po, err := s.db.Get[projectPO](ctx, "SELECT * FROM projects WHERE ward_organization_id = @org AND ward_organization_id <> ''", cask.Args{"org": organizationID})
	return po.domain(), mapErr(err)
}

// Projects lists the projects by name.
func (s *Store) Projects(ctx context.Context) ([]access.Project, error) {
	rows, err := s.db.List[projectPO](ctx, "SELECT * FROM projects ORDER BY lower(name)")
	return mapRows(rows, projectPO.domain), err
}

// Project returns a project by ID.
func (s *Store) Project(ctx context.Context, id uuid.UUID) (access.Project, error) {
	po, err := s.projects.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// CreateProject inserts p, setting its ID and times.
func (s *Store) CreateProject(ctx context.Context, p *access.Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.ID = uuid.NewV7()
	p.CreatedAt = s.stamp()
	p.UpdatedAt = p.CreatedAt
	po := projectPO{ID: p.ID, Name: p.Name, Description: p.Description, WardOrganizationID: p.WardOrganizationID, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
	return mapErr(s.projects.Insert(ctx, &po))
}

// UpdateProject writes p.
func (s *Store) UpdateProject(ctx context.Context, p *access.Project) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.UpdatedAt = s.stamp()
	po := projectPO{ID: p.ID, Name: p.Name, Description: p.Description, WardOrganizationID: p.WardOrganizationID, UpdatedAt: p.UpdatedAt}
	return mapErr(s.projects.Update(ctx, &po, &po.Name, &po.Description, &po.WardOrganizationID, &po.UpdatedAt))
}

// DeleteProject deletes a project; its keys lose their project.
func (s *Store) DeleteProject(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.projects.Delete(ctx, id))
}

// --- keys ---

type keyPO struct {
	ApplicationID uuid.UUID           `db:"application_id"`
	DenyAll       bool                `db:"deny_all"`
	ID            string              `db:"id,pk"`
	Hash          []byte              `db:"hash"`
	Name          string              `db:"name"`
	MemberID      uuid.UUID           `db:"member_id"`
	ProjectID     *uuid.UUID          `db:"project_id"`
	Admin         bool                `db:"admin"`
	Allowed       cask.JSON[[]string] `db:"allowed"`
	RPM           int                 `db:"rpm"`
	TPM           int                 `db:"tpm"`
	ExpiresAt     *time.Time          `db:"expires_at"`
	RevokedAt     *time.Time          `db:"revoked_at"`
	LastUsedAt    *time.Time          `db:"last_used_at"`
	CreatedAt     time.Time           `db:"created_at"`
}

func (po keyPO) domain() access.Key {
	k := access.Key{
		ID: po.ID, Name: po.Name, MemberID: po.MemberID, ProjectID: po.ProjectID, Admin: po.Admin, ApplicationID: po.ApplicationID, DenyAll: po.DenyAll,
		Allowed: po.Allowed.V, RPM: po.RPM, TPM: po.TPM, ExpiresAt: po.ExpiresAt, RevokedAt: po.RevokedAt,
		LastUsedAt: po.LastUsedAt, CreatedAt: po.CreatedAt,
	}
	copy(k.Hash[:], po.Hash)
	return k
}

func keyRow(k *access.Key) keyPO {
	allowed := k.Allowed
	if allowed == nil {
		allowed = []string{}
	}
	return keyPO{
		ID: k.ID, Hash: k.Hash[:], Name: k.Name, MemberID: k.MemberID, ProjectID: k.ProjectID, Admin: k.Admin, ApplicationID: k.ApplicationID, DenyAll: k.DenyAll,
		Allowed: cask.JSON[[]string]{V: allowed}, RPM: k.RPM, TPM: k.TPM, ExpiresAt: k.ExpiresAt, RevokedAt: k.RevokedAt,
		LastUsedAt: k.LastUsedAt, CreatedAt: k.CreatedAt,
	}
}

// Key returns a key by ID.
func (s *Store) Key(ctx context.Context, id string) (access.Key, error) {
	po, err := s.apiKeys.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// CreateKey inserts k, whose ID and hash the caller set.
func (s *Store) CreateKey(ctx context.Context, k *access.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	if k.ApplicationID == (uuid.UUID{}) {
		k.ApplicationID = app.DefaultID
	}
	k.CreatedAt = s.stamp()
	po := keyRow(k)
	err := s.apiKeys.Insert(ctx, &po)
	if err != nil && isForeignKey(err) {
		return domain.Invalid("member_id", "unknown member, application or project")
	}
	return mapErr(err)
}

// UpdateKey writes the settable fields of k: name, project, admin,
// allowed, rpm, tpm, expiry and revocation.
func (s *Store) UpdateKey(ctx context.Context, k *access.Key) error {
	if err := k.Validate(); err != nil {
		return err
	}
	po := keyRow(k)
	err := s.apiKeys.Update(ctx, &po, &po.Name, &po.ProjectID, &po.Admin, &po.DenyAll, &po.Allowed, &po.RPM, &po.TPM, &po.ExpiresAt, &po.RevokedAt)
	if err != nil && isForeignKey(err) {
		return domain.Invalid("project_id", "names no project")
	}
	return mapErr(err)
}

// DeleteKey deletes a key.
func (s *Store) DeleteKey(ctx context.Context, id string) error {
	return mapErr(s.apiKeys.Delete(ctx, id))
}

// TouchKeys records that the keys were used at t.
func (s *Store) TouchKeys(ctx context.Context, ids []string, t time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.db.Exec(ctx, "UPDATE keys SET last_used_at = @t WHERE id IN (@ids) AND (last_used_at IS NULL OR last_used_at < @t)",
		cask.Args{"t": t, "ids": ids})
	return err
}

// --- providers ---

type providerPO struct {
	ID             uuid.UUID                        `db:"id,pk"`
	Name           string                           `db:"name"`
	Preset         string                           `db:"preset"`
	Endpoints      cask.JSON[map[string]string]     `db:"endpoints"`
	Headers        cask.JSON[map[string]string]     `db:"headers"`
	Options        cask.JSON[map[string]string]     `db:"options"`
	Proxy          string                           `db:"proxy"`
	Disabled       bool                             `db:"disabled"`
	DisabledReason string                           `db:"disabled_reason"`
	DisabledBy     string                           `db:"disabled_by"`
	NoProbe        bool                             `db:"no_probe"`
	Quota          *cask.JSON[upstream.QuotaSource] `db:"quota"`
	Rewrite        cask.JSON[[]rewrite.Rule]        `db:"rewrite"`
	CreatedAt      time.Time                        `db:"created_at"`
	UpdatedAt      time.Time                        `db:"updated_at"`
}

func (po providerPO) domain() upstream.Provider {
	return upstream.Provider{
		ID: po.ID, Name: po.Name, Preset: po.Preset, Endpoints: po.Endpoints.V,
		Headers: po.Headers.V, Options: po.Options.V, Proxy: po.Proxy, Disabled: po.Disabled, DisabledReason: po.DisabledReason,
		DisabledBy: po.DisabledBy, NoProbe: po.NoProbe, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
		Quota: jsonPtr(po.Quota), Rewrite: po.Rewrite.V,
	}
}

func providerRow(p *upstream.Provider) providerPO {
	endpoints, headers, options := p.Endpoints, p.Headers, p.Options
	if endpoints == nil {
		endpoints = map[string]string{}
	}
	if headers == nil {
		headers = map[string]string{}
	}
	if options == nil {
		options = map[string]string{}
	}
	return providerPO{
		ID: p.ID, Name: p.Name, Preset: p.Preset, Endpoints: cask.JSON[map[string]string]{V: endpoints},
		Headers: cask.JSON[map[string]string]{V: headers},
		Options: cask.JSON[map[string]string]{V: options}, Proxy: p.Proxy, Disabled: p.Disabled, DisabledReason: p.DisabledReason,
		DisabledBy: p.DisabledBy, NoProbe: p.NoProbe, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
		Quota: toJSONPtr(p.Quota), Rewrite: cask.JSON[[]rewrite.Rule]{V: rules(p.Rewrite)},
	}
}

// rules stores no rules as an empty list, as the column's default does.
func rules(r []rewrite.Rule) []rewrite.Rule {
	if r == nil {
		return []rewrite.Rule{}
	}
	return r
}

// jsonPtr and toJSONPtr convert an optional JSON column.
func jsonPtr[T any](j *cask.JSON[T]) *T {
	if j == nil {
		return nil
	}
	v := j.V
	return &v
}

func toJSONPtr[T any](v *T) *cask.JSON[T] {
	if v == nil {
		return nil
	}
	return &cask.JSON[T]{V: *v}
}

// withCredentials adds their credentials, decrypted, to providers.
func (s *Store) withCredentials(ctx context.Context, list []upstream.Provider) ([]upstream.Provider, error) {
	if len(list) == 0 {
		return list, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	rows, err := s.db.List[credentialPO](ctx, "SELECT * FROM provider_credentials WHERE provider_id IN (@ids) ORDER BY created_at, id",
		cask.Args{"ids": ids})
	if err != nil {
		return nil, err
	}
	byProvider := map[uuid.UUID][]upstream.Credential{}
	for _, po := range rows {
		c, err := s.credentialDomain(po)
		if err != nil {
			return nil, err
		}
		byProvider[c.ProviderID] = append(byProvider[c.ProviderID], c)
	}
	for i := range list {
		list[i].Credentials = byProvider[list[i].ID]
	}
	return list, nil
}

// Providers lists the providers by name, with decrypted credentials.
func (s *Store) Providers(ctx context.Context) ([]upstream.Provider, error) {
	rows, err := s.db.List[providerPO](ctx, "SELECT * FROM providers ORDER BY lower(name)")
	if err != nil {
		return nil, err
	}
	return s.withCredentials(ctx, mapRows(rows, providerPO.domain))
}

// Provider returns a provider by ID, with its decrypted credentials.
func (s *Store) Provider(ctx context.Context, id uuid.UUID) (upstream.Provider, error) {
	po, err := s.providers.Get(ctx, id)
	if err != nil {
		return upstream.Provider{}, mapErr(err)
	}
	list, err := s.withCredentials(ctx, []upstream.Provider{po.domain()})
	if err != nil {
		return upstream.Provider{}, err
	}
	return list[0], nil
}

// CreateProvider inserts p and its credentials, setting their IDs and
// times. p.Credential, when set, becomes a credential labelled "default".
// The caller validated p against the presets.
func (s *Store) CreateProvider(ctx context.Context, p *upstream.Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.Credential != "" && len(p.Credentials) > 0 {
		return domain.Invalid("credential", "give credential or credentials, not both")
	}
	p.ID = uuid.NewV7()
	p.CreatedAt = s.stamp()
	p.UpdatedAt = p.CreatedAt
	creds := p.Credentials
	if p.Credential != "" {
		creds = []upstream.Credential{{Label: upstream.DefaultCredential, Secret: p.Credential}}
	}
	for i := range creds {
		if err := creds[i].Validate(); err != nil {
			return err
		}
	}
	return s.db.Tx(ctx, func(ctx context.Context) error {
		po := providerRow(p)
		if err := s.providers.Insert(ctx, &po); err != nil {
			return mapErr(err)
		}
		for i := range creds {
			creds[i].ProviderID = p.ID
			if err := s.CreateCredential(ctx, &creds[i]); err != nil {
				return err
			}
		}
		p.Credential, p.Credentials = "", creds
		return nil
	})
}

// UpdateProvider writes p's own fields; its credentials change with
// [Store.UpdateCredential] and the like.
func (s *Store) UpdateProvider(ctx context.Context, p *upstream.Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}
	p.UpdatedAt = s.stamp()
	po := providerRow(p)
	return mapErr(s.providers.Update(ctx, &po, &po.Name, &po.Preset, &po.Endpoints, &po.Headers,
		&po.Options, &po.Proxy, &po.Disabled, &po.DisabledReason, &po.DisabledBy, &po.NoProbe, &po.Quota, &po.Rewrite, &po.UpdatedAt))
}

// DisableProvider turns a provider off with a reason, unless it is off.
// It reports whether it changed the provider.
func (s *Store) DisableProvider(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	n, err := s.providers.UpdateWhere(ctx, cask.Args{"id": id, "disabled": false},
		cask.Args{"disabled": true, "disabled_reason": reason, "disabled_by": upstream.DisabledAuto, "updated_at": s.stamp()})
	return n > 0, err
}

// EnableProvider turns on a provider that weir turned off, after a probe
// succeeded; one an admin turned off stays off. It reports whether it
// changed the provider.
func (s *Store) EnableProvider(ctx context.Context, id uuid.UUID) (bool, error) {
	n, err := s.providers.UpdateWhere(ctx, cask.Args{"id": id, "disabled": true, "disabled_by": upstream.DisabledAuto},
		cask.Args{"disabled": false, "disabled_reason": "", "disabled_by": "", "updated_at": s.stamp()})
	return n > 0, err
}

// DeleteProvider deletes a provider and its credentials.
func (s *Store) DeleteProvider(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.providers.Delete(ctx, id))
}

// --- credentials ---

type credentialPO struct {
	ID             uuid.UUID `db:"id,pk"`
	ProviderID     uuid.UUID `db:"provider_id"`
	Label          string    `db:"label"`
	Secret         string    `db:"secret"`
	Weight         int       `db:"weight"`
	Disabled       bool      `db:"disabled"`
	DisabledReason string    `db:"disabled_reason"`
	DisabledBy     string    `db:"disabled_by"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

func (s *Store) credentialDomain(po credentialPO) (upstream.Credential, error) {
	secret, err := s.keys.OpenString(po.Secret, po.ID.String())
	if err != nil {
		return upstream.Credential{}, errors.Join(errors.New("credential "+po.Label+" of provider "+po.ProviderID.String()+" does not decrypt; check secrets.key"), err)
	}
	return upstream.Credential{
		ID: po.ID, ProviderID: po.ProviderID, Label: po.Label, Secret: secret, Weight: po.Weight,
		Disabled: po.Disabled, DisabledReason: po.DisabledReason, DisabledBy: po.DisabledBy,
		CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}, nil
}

func (s *Store) credentialRow(c *upstream.Credential) credentialPO {
	return credentialPO{
		ID: c.ID, ProviderID: c.ProviderID, Label: c.Label, Secret: s.keys.SealString(c.Secret, c.ID.String()), Weight: c.Weight,
		Disabled: c.Disabled, DisabledReason: c.DisabledReason, DisabledBy: c.DisabledBy,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

// Credentials lists a provider's credentials, oldest first.
func (s *Store) Credentials(ctx context.Context, provider uuid.UUID) ([]upstream.Credential, error) {
	rows, err := s.db.List[credentialPO](ctx, "SELECT * FROM provider_credentials WHERE provider_id = @id ORDER BY created_at, id",
		cask.Args{"id": provider})
	if err != nil {
		return nil, err
	}
	out := make([]upstream.Credential, 0, len(rows))
	for _, po := range rows {
		c, err := s.credentialDomain(po)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Credential returns a credential by ID.
func (s *Store) Credential(ctx context.Context, id uuid.UUID) (upstream.Credential, error) {
	po, err := s.credentials.Get(ctx, id)
	if err != nil {
		return upstream.Credential{}, mapErr(err)
	}
	return s.credentialDomain(po)
}

// CreateCredential inserts c into its provider's pool, setting its ID and
// times.
func (s *Store) CreateCredential(ctx context.Context, c *upstream.Credential) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c.ID = uuid.NewV7()
	c.CreatedAt = s.stamp()
	c.UpdatedAt = c.CreatedAt
	po := s.credentialRow(c)
	err := s.credentials.Insert(ctx, &po)
	if err != nil && isForeignKey(err) {
		return domain.ErrNotFound
	}
	return mapErr(err)
}

// UpdateCredential writes c, sealing its secret again.
func (s *Store) UpdateCredential(ctx context.Context, c *upstream.Credential) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c.UpdatedAt = s.stamp()
	po := s.credentialRow(c)
	return mapErr(s.credentials.Update(ctx, &po, &po.Label, &po.Secret, &po.Weight, &po.Disabled,
		&po.DisabledReason, &po.DisabledBy, &po.UpdatedAt))
}

// DeleteCredential deletes a credential.
func (s *Store) DeleteCredential(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.credentials.Delete(ctx, id))
}

// DisableCredential turns a credential off with a reason, after the
// upstream refused it, unless it is off. It reports whether it changed
// the credential.
func (s *Store) DisableCredential(ctx context.Context, id uuid.UUID, reason string) (bool, error) {
	n, err := s.credentials.UpdateWhere(ctx, cask.Args{"id": id, "disabled": false},
		cask.Args{"disabled": true, "disabled_reason": reason, "disabled_by": upstream.DisabledAuto, "updated_at": s.stamp()})
	return n > 0, err
}

// EnableCredential turns on a credential that weir turned off, after a
// probe succeeded; one an admin turned off stays off. It reports whether
// it changed the credential.
func (s *Store) EnableCredential(ctx context.Context, id uuid.UUID) (bool, error) {
	n, err := s.credentials.UpdateWhere(ctx, cask.Args{"id": id, "disabled": true, "disabled_by": upstream.DisabledAuto},
		cask.Args{"disabled": false, "disabled_reason": "", "disabled_by": "", "updated_at": s.stamp()})
	return n > 0, err
}

// ResealCredentials seals again the secrets sealed with an old key and
// reports how many it changed.
func (s *Store) ResealCredentials(ctx context.Context) (int, error) {
	rows, err := s.db.List[credentialPO](ctx, "SELECT * FROM provider_credentials")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, po := range rows {
		if !s.keys.StaleString(po.Secret) {
			continue
		}
		c, err := s.credentialDomain(po)
		if err != nil {
			return n, err
		}
		po.Secret = s.keys.SealString(c.Secret, po.ID.String())
		if err := s.credentials.Update(ctx, &po, &po.Secret); err != nil {
			return n, err
		}
		n++
	}
	alerts, err := s.db.List[alertEndpointPO](ctx, "SELECT * FROM alert_endpoints")
	if err != nil {
		return n, err
	}
	for _, po := range alerts {
		if !s.keys.StaleString(po.URL) && !s.keys.StaleString(po.Secret) {
			continue
		}
		e, err := s.alertDomain(po)
		if err != nil {
			return n, err
		}
		row := s.alertRow(&e)
		if err := s.alerts.Update(ctx, &row, &row.URL, &row.Secret); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// --- routes ---

type routePO struct {
	ID          uuid.UUID                   `db:"id,pk"`
	Name        string                      `db:"name"`
	Description string                      `db:"description"`
	Kind        string                      `db:"kind"`
	Strategy    string                      `db:"strategy"`
	Sticky      bool                        `db:"sticky"`
	Stickiness  string                      `db:"stickiness"`
	Targets     cask.JSON[[]routing.Target] `db:"targets"`
	Rewrite     cask.JSON[[]rewrite.Rule]   `db:"rewrite"`
	CreatedAt   time.Time                   `db:"created_at"`
	UpdatedAt   time.Time                   `db:"updated_at"`
}

func (po routePO) domain() routing.Route {
	return routing.Route{ID: po.ID, Name: po.Name, Description: po.Description, Kind: po.Kind, Strategy: routing.Strategy(po.Strategy),
		Sticky: po.Sticky, Stickiness: routing.Stickiness(po.Stickiness), Targets: po.Targets.V, Rewrite: po.Rewrite.V, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt}
}

func routeRow(r *routing.Route) routePO {
	return routePO{ID: r.ID, Name: r.Name, Description: r.Description, Kind: r.Kind, Strategy: string(r.Strategy), Sticky: r.Sticky,
		Stickiness: string(r.Stickiness), Targets: cask.JSON[[]routing.Target]{V: r.Targets}, Rewrite: cask.JSON[[]rewrite.Rule]{V: rules(r.Rewrite)}, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// Routes lists the routes by name.
func (s *Store) Routes(ctx context.Context) ([]routing.Route, error) {
	rows, err := s.db.List[routePO](ctx, "SELECT * FROM routes ORDER BY lower(name)")
	return mapRows(rows, routePO.domain), err
}

// Route returns a route by ID.
func (s *Store) Route(ctx context.Context, id uuid.UUID) (routing.Route, error) {
	po, err := s.routes.Get(ctx, id)
	return po.domain(), mapErr(err)
}

// CreateRoute inserts r, setting its ID and times.
func (s *Store) CreateRoute(ctx context.Context, r *routing.Route) error {
	if err := r.Validate(); err != nil {
		return err
	}
	r.ID = uuid.NewV7()
	r.CreatedAt = s.stamp()
	r.UpdatedAt = r.CreatedAt
	po := routeRow(r)
	return mapErr(s.routes.Insert(ctx, &po))
}

// UpdateRoute writes r, replacing its targets.
func (s *Store) UpdateRoute(ctx context.Context, r *routing.Route) error {
	if err := r.Validate(); err != nil {
		return err
	}
	r.UpdatedAt = s.stamp()
	po := routeRow(r)
	return mapErr(s.routes.Update(ctx, &po, &po.Name, &po.Description, &po.Kind, &po.Strategy, &po.Sticky, &po.Stickiness, &po.Targets, &po.Rewrite, &po.UpdatedAt))
}

// DeleteRoute deletes a route.
func (s *Store) DeleteRoute(ctx context.Context, id uuid.UUID) error {
	return mapErr(s.routes.Delete(ctx, id))
}

// --- models ---

type modelPO struct {
	Name          string                 `db:"name,pk"`
	Price         *cask.JSON[toll.Price] `db:"price"`
	ContextWindow int                    `db:"context_window"`
	MaxOutput     int                    `db:"max_output_tokens"`
	UpdatedAt     time.Time              `db:"updated_at"`
}

func (po modelPO) domain() routing.Model {
	m := routing.Model{Name: po.Name, ContextWindow: po.ContextWindow, MaxOutputTokens: po.MaxOutput, UpdatedAt: po.UpdatedAt}
	if po.Price != nil {
		price := po.Price.V
		m.Price = &price
	}
	return m
}

// Models lists the models by name.
func (s *Store) Models(ctx context.Context) ([]routing.Model, error) {
	rows, err := s.db.List[modelPO](ctx, "SELECT * FROM models ORDER BY name")
	return mapRows(rows, modelPO.domain), err
}

// PutModel inserts or replaces m.
func (s *Store) PutModel(ctx context.Context, m *routing.Model) error {
	if err := m.Validate(); err != nil {
		return err
	}
	m.UpdatedAt = s.stamp()
	po := modelPO{Name: m.Name, ContextWindow: m.ContextWindow, MaxOutput: m.MaxOutputTokens, UpdatedAt: m.UpdatedAt}
	if m.Price != nil {
		po.Price = &cask.JSON[toll.Price]{V: *m.Price}
	}
	return mapErr(s.models.Upsert(ctx, &po))
}

// Model returns a model's settings by name.
func (s *Store) Model(ctx context.Context, name string) (routing.Model, error) {
	po, err := s.models.Get(ctx, name)
	return po.domain(), mapErr(err)
}

// DeleteModel deletes a model.
func (s *Store) DeleteModel(ctx context.Context, name string) error {
	return mapErr(s.models.Delete(ctx, name))
}

// --- budgets ---

type budgetPO struct {
	Subject   string                   `db:"subject,pk"`
	Limits    cask.JSON[[]spend.Limit] `db:"limits"`
	UpdatedAt time.Time                `db:"updated_at"`
}

func (po budgetPO) domain() spend.Budget {
	return spend.Budget{Subject: po.Subject, Limits: po.Limits.V, UpdatedAt: po.UpdatedAt}
}

// Budgets lists the budgets by subject.
func (s *Store) Budgets(ctx context.Context) ([]spend.Budget, error) {
	rows, err := s.db.List[budgetPO](ctx, "SELECT * FROM budgets ORDER BY subject")
	return mapRows(rows, budgetPO.domain), err
}

// Budget returns the budget of a subject.
func (s *Store) Budget(ctx context.Context, subject string) (spend.Budget, error) {
	po, err := s.budgets.Get(ctx, subject)
	return po.domain(), mapErr(err)
}

// PutBudget inserts or replaces b.
func (s *Store) PutBudget(ctx context.Context, b *spend.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	b.UpdatedAt = s.stamp()
	po := budgetPO{Subject: b.Subject, Limits: cask.JSON[[]spend.Limit]{V: b.Limits}, UpdatedAt: b.UpdatedAt}
	return mapErr(s.budgets.Upsert(ctx, &po))
}

// DeleteBudget deletes the budget of a subject.
func (s *Store) DeleteBudget(ctx context.Context, subject string) error {
	return mapErr(s.budgets.Delete(ctx, subject))
}

// --- audit ---

type auditPO struct {
	ID            uuid.UUID                 `db:"id,pk"`
	CreatedAt     time.Time                 `db:"created_at"`
	ActorKeyID    string                    `db:"actor_key_id"`
	ActorMemberID *uuid.UUID                `db:"actor_member_id"`
	Action        string                    `db:"action"`
	Resource      string                    `db:"resource"`
	ResourceID    string                    `db:"resource_id"`
	Detail        cask.JSON[map[string]any] `db:"detail"`
}

// Audit records an entry.
func (s *Store) Audit(ctx context.Context, e audit.Entry) error {
	detail := e.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	po := auditPO{ID: uuid.NewV7(), CreatedAt: s.stamp(), ActorKeyID: e.ActorKeyID, ActorMemberID: e.ActorMemberID,
		Action: e.Action, Resource: e.Resource, ResourceID: e.ResourceID, Detail: cask.JSON[map[string]any]{V: detail}}
	return s.audit.Insert(ctx, &po)
}

func (po auditPO) domain() audit.Entry {
	return audit.Entry{ID: po.ID, CreatedAt: po.CreatedAt, ActorKeyID: po.ActorKeyID, ActorMemberID: po.ActorMemberID,
		Action: po.Action, Resource: po.Resource, ResourceID: po.ResourceID, Detail: po.Detail.V}
}

func mapRows[P, D any](rows []P, f func(P) D) []D {
	out := make([]D, len(rows))
	for i, r := range rows {
		out[i] = f(r)
	}
	return out
}
