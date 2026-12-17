package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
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
	mu       sync.Mutex
	until    time.Time
	attempts map[string]int
	total    int
	slots    chan struct{}
}

const sessionCookie = "__Host-weir"

func (c *console) routes(m *http.ServeMux, admin func(string, handler)) {
	c.slots = make(chan struct{}, 2)
	protect := http.NewCrossOriginProtection()
	m.Handle("POST /weir/v1/auth/login", protect.Handler(trans.HandlerFunc(c.login)))
	m.Handle("POST /weir/v1/auth/logout", protect.Handler(trans.HandlerFunc(c.logout)))
	admin("PUT /weir/v1/admin/members/{id}/password", c.setPassword)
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

func (c *console) allow(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().After(c.until) {
		c.until = time.Now().Add(time.Minute)
		c.attempts = make(map[string]int)
		c.total = 0
	}
	if c.total >= 60 || c.attempts[name] >= 6 {
		return false
	}
	c.total++
	c.attempts[name]++
	return true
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
	if !c.allow(name) {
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
	var raw [32]byte
	rand.Read(raw[:])
	cookie := &http.Cookie{Name: sessionCookie, Value: base64.RawURLEncoding.EncodeToString(raw[:]), Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	ttl := 12 * time.Hour
	if in.Remember {
		ttl = 30 * 24 * time.Hour
		cookie.MaxAge = int(ttl.Seconds())
	}
	if err := c.StartSession(r.Context(), id, digest, digestToken(cookie.Value), ttl); err != nil {
		return fail(err)
	}
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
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
