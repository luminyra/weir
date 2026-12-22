package mcp

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/weir/internal/domain/mcp"
)

// listTimeout bounds reading a server's tools, and listRetry is how long
// a server that failed is left alone.
const (
	listTimeout = 30 * time.Second
	listRetry   = 30 * time.Second
)

// Catalog holds the servers and grants this instance serves and the tools
// the servers told it. It reads a server's tools when somebody who may use
// it first asks, reads them again in the background once they are older
// than the TTL, and keeps the last ones while a server fails. It is safe
// for concurrent use.
type Catalog struct {
	client  Client
	ttl     time.Duration
	timeout time.Duration
	logger  *slog.Logger
	now     func() time.Time

	mu      sync.Mutex
	servers map[uuid.UUID]mcp.Server
	names   map[string]uuid.UUID
	grants  map[uuid.UUID][]mcp.Grant // by application
	entries map[uuid.UUID]*entry
	version uint64
}

// entry is what is known of a server as it was configured at a time.
type entry struct {
	at      time.Time
	status  Status
	triedAt time.Time
	loading chan struct{} // closed when the read under way ends
}

// Status is what a server last answered when asked for its tools.
type Status struct {
	mcp.Listing
	// ReadAt is when Listing was read; zero when it never was.
	ReadAt time.Time
	// Err is why the last read failed, empty when it did not.
	Err string
}

// CatalogConfig configures a [Catalog].
type CatalogConfig struct {
	Client Client
	// TTL is how old tools may grow before they are read again.
	TTL time.Duration
	// Timeout bounds a call of a server that sets none.
	Timeout time.Duration
	Logger  *slog.Logger
}

// NewCatalog returns a catalog without servers; [Catalog.Apply] sets them.
func NewCatalog(c CatalogConfig) *Catalog {
	return &Catalog{client: c.Client, ttl: cmp.Or(c.TTL, 5*time.Minute), timeout: cmp.Or(c.Timeout, time.Minute), logger: cmp.Or(c.Logger, slog.Default()),
		now: time.Now, entries: map[uuid.UUID]*entry{}}
}

// Client returns the client the catalog reads with.
func (c *Catalog) Client() Client { return c.client }

// Timeout is how long a call of a server may take.
func (c *Catalog) Timeout(s mcp.Server) time.Duration { return s.Timeout(c.timeout) }

// Apply sets the servers and grants to serve.
func (c *Catalog) Apply(servers []mcp.Server, grants []mcp.Grant) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.servers = make(map[uuid.UUID]mcp.Server, len(servers))
	c.names = make(map[string]uuid.UUID, len(servers))
	for _, s := range servers {
		c.servers[s.ID] = s
		c.names[s.Name] = s.ID
	}
	c.grants = map[uuid.UUID][]mcp.Grant{}
	for _, g := range grants {
		c.grants[g.Application] = append(c.grants[g.Application], g)
	}
	for id := range c.entries {
		if _, ok := c.servers[id]; !ok {
			delete(c.entries, id)
		}
	}
	c.version++
	c.client.Forget(func(id uuid.UUID) bool { _, ok := c.servers[id]; return ok })
}

// Allowed returns the server when it is on and the application may use its
// tool, by the server's name of it.
func (c *Catalog) Allowed(application, server uuid.UUID, tool string) (mcp.Server, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.servers[server]
	if !ok || !s.Enabled {
		return mcp.Server{}, false
	}
	for _, g := range c.grants[application] {
		if g.Server == server && g.Allows(tool) {
			return s, true
		}
	}
	return mcp.Server{}, false
}

// ServerOf returns the name of the server a tool's public name belongs
// to, when there is one.
func (c *Catalog) ServerOf(name string) string {
	server, _, ok := strings.Cut(name, mcp.Separator)
	if !ok {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.names[server]; !ok {
		return ""
	}
	return server
}

// Offer is a tool of a server.
type Offer struct {
	Server uuid.UUID
	// Name is the tool's public name, with the server's before it.
	Name string
	mcp.Tool
	// Timeout bounds a call.
	Timeout time.Duration
}

// Offers returns the known tools of every server that is on, by name, and
// a version that changes when they may have.
func (c *Catalog) Offers() (uint64, []Offer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []Offer
	for id, e := range c.entries {
		s := c.servers[id]
		if !s.Enabled || !e.at.Equal(s.UpdatedAt) {
			continue
		}
		for _, t := range e.status.Tools {
			out = append(out, Offer{Server: id, Name: s.Name + mcp.Separator + t.Name, Tool: t, Timeout: s.Timeout(c.timeout)})
		}
	}
	slices.SortFunc(out, func(a, b Offer) int { return strings.Compare(a.Name, b.Name) })
	return c.version, out
}

// Version is the version [Catalog.Offers] would return.
func (c *Catalog) Version() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

// Ensure has the tools of the servers granted to an application read. It
// waits for those not asked before, and lets the others be read in the
// background, so that a server that fails holds nobody up more than once.
// Until it answers, it is left out.
func (c *Catalog) Ensure(ctx context.Context, application uuid.UUID) {
	var wait []chan struct{}
	c.mu.Lock()
	for _, g := range c.grants[application] {
		s, ok := c.servers[g.Server]
		if !ok || !s.Enabled {
			continue
		}
		e, now := c.entry(s), c.now()
		fresh := !e.status.ReadAt.IsZero() && now.Sub(e.status.ReadAt) < c.ttl
		if e.loading == nil && !fresh && now.Sub(e.triedAt) >= listRetry {
			c.load(ctx, s, e)
		}
		if e.loading != nil && e.triedAt.IsZero() {
			wait = append(wait, e.loading)
		}
	}
	c.mu.Unlock()
	for _, ch := range wait {
		select {
		case <-ch:
		case <-ctx.Done():
			return
		}
	}
}

// entry returns the entry of a server, a new one when its configuration
// changed. c.mu is held.
func (c *Catalog) entry(s mcp.Server) *entry {
	e := c.entries[s.ID]
	if e == nil || !e.at.Equal(s.UpdatedAt) {
		e = &entry{at: s.UpdatedAt}
		c.entries[s.ID] = e
	}
	return e
}

// load starts reading a server's tools, for everybody who waits for them
// and so not under ctx's deadline. c.mu is held.
func (c *Catalog) load(ctx context.Context, s mcp.Server, e *entry) {
	done := make(chan struct{})
	e.loading = done
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), min(listTimeout, s.Timeout(c.timeout)))
		defer cancel()
		l, err := c.client.Tools(ctx, s)
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = errors.New("the server did not list its tools in time")
		}
		c.mu.Lock()
		e.loading, e.triedAt = nil, c.now()
		if err != nil {
			e.status.Err = err.Error()
		} else {
			e.status = Status{Listing: l, ReadAt: e.triedAt}
			c.version++
		}
		c.mu.Unlock()
		if err != nil {
			c.logger.WarnContext(ctx, "cannot read the tools of an MCP server", slog.String("server", s.Name), slog.Any("error", err))
		}
		for _, t := range l.Skipped {
			c.logger.WarnContext(ctx, "MCP tool left out", slog.String("server", s.Name), slog.String("tool", clip(t.Name, 128)), slog.String("reason", t.Reason))
		}
	}()
}

func clip(s string, n int) string { return strings.ToValidUTF8(s[:min(len(s), n)], "") }

// Refresh reads a server's tools now and returns what it answered.
func (c *Catalog) Refresh(ctx context.Context, s mcp.Server) Status {
	c.mu.Lock()
	e := c.entry(s)
	if e.loading == nil {
		c.load(ctx, s, e)
	}
	done := e.loading
	c.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.status
}

// Status returns what a server last answered; false when it was not asked
// since its configuration changed.
func (c *Catalog) Status(s mcp.Server) (Status, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[s.ID]
	if e == nil || !e.at.Equal(s.UpdatedAt) {
		return Status{}, false
	}
	return e.status, true
}
