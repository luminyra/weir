package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"golang.org/x/crypto/argon2"

	"github.com/luminyra/weir/internal/application/inference"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
)

type ConsoleStore interface {
	SetPassword(context.Context, access.Actor, uuid.UUID, []byte, []byte) error
	Password(context.Context, string) (uuid.UUID, []byte, []byte, error)
	StartSession(context.Context, uuid.UUID, []byte, []byte, time.Duration) error
	SessionMember(context.Context, []byte) (access.Member, error)
	EndSession(context.Context, []byte) error
}

type console struct {
	ConsoleStore
	mu      sync.Mutex
	until   time.Time
	sources map[netip.Prefix]int // attempts by client address, see allow
	pairs   map[loginPair]int    // attempts by client address and name
	slots   chan struct{}
}

// loginPair is a client address and a member name that it tried.
type loginPair struct {
	source netip.Prefix
	name   string
}

// Login attempts allowed per minute: from one client address, and from
// one client address for one name. There is no limit across clients, so
// that nobody can lock the admins out by failing to log in; the two
// argon2 slots bound the work all clients can cause.
const (
	loginsPerSource = 20
	loginsPerName   = 6
	// maxLoginSources bounds the addresses remembered within a minute.
	maxLoginSources = 10000
)

const sessionCookie = "__Host-weir"

func (c *console) routes(m *http.ServeMux, admin, self func(string, handler)) {
	c.slots = make(chan struct{}, 2)
	protect := http.NewCrossOriginProtection()
	m.Handle("POST /weir/v1/auth/login", protect.Handler(trans.HandlerFunc(c.login)))
	m.Handle("POST /weir/v1/auth/logout", protect.Handler(trans.HandlerFunc(c.logout)))
	admin("PUT /weir/v1/admin/members/{id}/password", c.setPassword)
	self("PUT /weir/v1/me/password", c.changePassword)
}

// hasPassword reports whether a member signs in to the console with a
// password of their own.
func (c *console) hasPassword(ctx context.Context, m access.Member) bool {
	if m.Linked() {
		return false
	}
	id, _, _, err := c.Password(ctx, m.Name)
	return err == nil && id == m.ID
}

func digestToken(raw string) []byte {
	d := sha256.Sum256([]byte(raw))
	return d[:]
}

func (c *console) principal(r *http.Request) (*inference.Principal, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || http.NewCrossOriginProtection().Check(r) != nil {
		return nil, seal.ErrUnauthenticated
	}
	m, err := c.SessionMember(r.Context(), digestToken(cookie.Value))
	if errors.Is(err, domain.ErrNotFound) {
		return nil, seal.ErrUnauthenticated
	}
	if err != nil {
		return nil, inference.ErrUnavailable
	}
	return &inference.Principal{Console: true, Member: m, Key: &access.Key{MemberID: m.ID, Admin: m.Role == access.RoleAdmin}}, nil
}

// allow reports whether a login attempt from the client address remote,
// as in http.Request.RemoteAddr, for name may go ahead, and counts it.
// IPv6 clients count by their /64, which one host usually holds whole.
// An empty remote counts by name alone, across clients.
func (c *console) allow(remote, name string, now time.Time) bool {
	var source netip.Prefix
	if remote != "" {
		source = loginSource(remote)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.After(c.until) {
		c.until = now.Add(time.Minute)
		c.sources = make(map[netip.Prefix]int)
		c.pairs = make(map[loginPair]int)
	}
	pair := loginPair{source, name}
	if c.pairs[pair] >= loginsPerName {
		return false
	}
	if remote != "" {
		n, known := c.sources[source]
		if n >= loginsPerSource || (!known && len(c.sources) >= maxLoginSources) {
			return false
		}
		c.sources[source]++
	}
	c.pairs[pair]++
	return true
}

// loginSource is the client of a request as allow counts it.
func loginSource(remote string) netip.Prefix {
	ap, err := netip.ParseAddrPort(remote)
	addr := ap.Addr()
	if err != nil {
		addr, _ = netip.ParseAddr(remote)
	}
	addr = addr.Unmap()
	bits := addr.BitLen()
	if addr.Is6() {
		bits = 64
	}
	p, _ := addr.Prefix(bits)
	return p
}

func passwordHash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func (c *console) login(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.Header.Get("X-Weir-Console") != "1" || decode(r, &in) != nil || len(in.Password) > 256 {
		return badRequest("invalid login request")
	}
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if !c.allow(r.RemoteAddr, name, time.Now()) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
		return nil
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		w.WriteHeader(429)
		return nil
	}
	id, salt, digest, err := c.Password(r.Context(), name)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if err != nil {
		salt = make([]byte, 16)
	}
	if subtle.ConstantTimeCompare(passwordHash(in.Password, salt), digest) != 1 || err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	if err := c.startSession(w, r, id, digest, in.Remember); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// startSession starts a console session for the member whose password
// digest is digest and sets its cookie: for 12 hours, or for 30 days in a
// cookie that outlives the browser when remember is set.
func (c *console) startSession(w http.ResponseWriter, r *http.Request, id uuid.UUID, digest []byte, remember bool) error {
	var raw [32]byte
	rand.Read(raw[:])
	cookie := &http.Cookie{Name: sessionCookie, Value: base64.RawURLEncoding.EncodeToString(raw[:]), Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	ttl := 12 * time.Hour
	if remember {
		ttl = 30 * 24 * time.Hour
		cookie.MaxAge = int(ttl.Seconds())
	}
	if err := c.StartSession(r.Context(), id, digest, digestToken(cookie.Value), ttl); err != nil {
		return fail(err)
	}
	http.SetCookie(w, cookie)
	return nil
}

func (c *console) logout(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get("X-Weir-Console") != "1" {
		return badRequest("invalid logout request")
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := c.EndSession(r.Context(), digestToken(cookie.Value)); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (c *console) setPassword(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	id, err := uuid.Parse(r.PathValue("id"))
	var in struct {
		Password string `json:"password"`
	}
	if err != nil || decode(r, &in) != nil || len([]rune(in.Password)) < 12 || len(in.Password) > 256 {
		return badRequest("use at least 12 characters and at most 256 bytes")
	}
	var salt [16]byte
	rand.Read(salt[:])
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		w.WriteHeader(429)
		return nil
	}
	if err := c.SetPassword(r.Context(), actorOf(p), id, salt[:], passwordHash(in.Password, salt[:])); err != nil {
		return fail(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// changePassword sets the signed-in member's own password. A member who
// has one must give it; one who has none yet (signed in with a key) sets
// it. Setting it ends every console session of the member; the session
// that asked is started again, so that it stays signed in.
func (c *console) changePassword(w http.ResponseWriter, r *http.Request, p *inference.Principal) error {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Current  string `json:"current"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if decode(r, &in) != nil || len(in.Current) > 256 || len([]rune(in.Password)) < 12 || len(in.Password) > 256 {
		return badRequest("use at least 12 characters and at most 256 bytes")
	}
	if p.Member.Linked() {
		return badRequest("ward signs you in: change your password there")
	}
	// Guesses at the current password count apart from sign-ins, by
	// member: the caller holds a session already.
	name := strings.ToLower(p.Member.Name)
	if !c.allow("", "me:"+p.Member.ID.String(), time.Now()) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
		return nil
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		w.WriteHeader(429)
		return nil
	}
	id, salt, digest, err := c.Password(r.Context(), name)
	switch {
	case errors.Is(err, domain.ErrNotFound):
	case err != nil:
		return err
	case id != p.Member.ID || subtle.ConstantTimeCompare(passwordHash(in.Current, salt), digest) != 1:
		return badRequest("the current password is wrong")
	}
	var fresh [16]byte
	rand.Read(fresh[:])
	next := passwordHash(in.Password, fresh[:])
	if err := c.SetPassword(r.Context(), actorOf(p), p.Member.ID, fresh[:], next); err != nil {
		return fail(err)
	}
	if p.Console {
		if err := c.startSession(w, r, p.Member.ID, next, in.Remember); err != nil {
			return err
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
