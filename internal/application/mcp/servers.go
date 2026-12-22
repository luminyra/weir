package mcp

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"uuid"

	"github.com/luminyra/writ"

	"github.com/luminyra/weir/internal/application/changes"
	"github.com/luminyra/weir/internal/application/page"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/mcp"
)

// Servers runs the use cases on MCP servers and their grants. Each change
// is a writ command in a file of its own (create_server.go, ...), built
// once in the layers that package changes describes.
type Servers struct {
	Repo      Repository
	Directory Directory
	// Catalog reads the servers' tools; nil when the configuration has the
	// MCP gateway off.
	Catalog *Catalog
	// AllowPrivateNetworks says that the client may reach servers on
	// private networks, which may then use plain HTTP.
	AllowPrivateNetworks bool
	Changes              Changes
	// Layers are the outermost layers of every command, such as
	// otelwrit's middleware and writ.Log; nil adds none.
	Layers []writ.Layer

	once sync.Once
	cmd  struct {
		create writ.Command[CreateServer, mcp.Server]
		update writ.Command[UpdateServer, mcp.Server]
		delete writ.Command[DeleteServer, struct{}]
		grant  writ.Command[GrantTools, mcp.Grant]
		revoke writ.Command[RevokeTools, struct{}]
	}
}

func (s *Servers) commands() *Servers {
	s.once.Do(func() {
		layers := changes.Layers(s.Layers, s.Changes.Commit(), true)
		s.cmd.create = writ.NewCommand("mcp.CreateServer", createServer{s}, layers...)
		s.cmd.update = writ.NewCommand("mcp.UpdateServer", updateServer{s}, layers...)
		s.cmd.delete = writ.NewCommand("mcp.DeleteServer", deleteServer{s}, layers...)
		s.cmd.grant = writ.NewCommand("mcp.GrantTools", grantTools{s}, layers...)
		s.cmd.revoke = writ.NewCommand("mcp.RevokeTools", revokeTools{s}, layers...)
	})
	return s
}

// List lists servers by name, with their secrets.
func (s *Servers) List(ctx context.Context, q page.Query) (page.Page[mcp.Server], error) {
	return s.Repo.MCPServersPage(ctx, q)
}

// Get returns a server by ID or name, with its secrets.
func (s *Servers) Get(ctx context.Context, ref string) (mcp.Server, error) {
	if id, err := uuid.Parse(ref); err == nil {
		return s.Repo.MCPServer(ctx, id)
	}
	return s.Repo.MCPServerByName(ctx, ref)
}

// Create adds a server.
func (s *Servers) Create(ctx context.Context, actor access.Actor, in mcp.Server) (mcp.Server, error) {
	return s.commands().cmd.create.Handle(ctx, CreateServer{By: actor, Server: in})
}

// Update changes the server ref names: headers the patch sets are
// replaced.
func (s *Servers) Update(ctx context.Context, actor access.Actor, ref string, patch Patch) (mcp.Server, error) {
	return s.commands().cmd.update.Handle(ctx, UpdateServer{By: actor, Ref: ref, Patch: patch})
}

// Delete deletes the server ref names and its grants.
func (s *Servers) Delete(ctx context.Context, actor access.Actor, ref string) error {
	_, err := s.commands().cmd.delete.Handle(ctx, DeleteServer{By: actor, Ref: ref})
	return err
}

// Grants lists the grants of the server ref names.
func (s *Servers) Grants(ctx context.Context, ref string) ([]mcp.Grant, error) {
	srv, err := s.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.Repo.MCPServerGrants(ctx, srv.ID)
}

// Grant lets an application use tools of a server, in place of those it
// was granted before.
func (s *Servers) Grant(ctx context.Context, actor access.Actor, server, application string, tools []string) (mcp.Grant, error) {
	return s.commands().cmd.grant.Handle(ctx, GrantTools{By: actor, Server: server, Application: application, Tools: tools})
}

// Revoke takes all the tools of a server away from an application.
func (s *Servers) Revoke(ctx context.Context, actor access.Actor, server, application string) error {
	_, err := s.commands().cmd.revoke.Handle(ctx, RevokeTools{By: actor, Server: server, Application: application})
	return err
}

// CallRequest narrows the call log to an application and a member, by ID
// or name, a server's name and an outcome; empty fields narrow nothing.
type CallRequest struct {
	Application, Member, Server, Outcome string
}

// Calls lists the call log, newest first.
func (s *Servers) Calls(ctx context.Context, req CallRequest, q page.Query) (page.Page[mcp.Call], error) {
	f := CallFilter{Server: req.Server, Outcome: req.Outcome}
	if req.Application != "" {
		a, err := s.Repo.Application(ctx, req.Application)
		if err != nil {
			return page.Page[mcp.Call]{}, err
		}
		f.Application = &a.ID
	}
	if req.Member != "" {
		m, err := s.Directory.Member(ctx, req.Member)
		if err != nil {
			return page.Page[mcp.Call]{}, err
		}
		f.Member = &m.ID
	}
	return s.Repo.MCPCallsPage(ctx, f, q)
}

// Tools returns what this instance last read of the tools of the server
// ref names, reading them now when refresh is set, whether or not the
// server is enabled.
func (s *Servers) Tools(ctx context.Context, ref string, refresh bool) (mcp.Server, Status, error) {
	srv, err := s.Get(ctx, ref)
	if err != nil {
		return mcp.Server{}, Status{}, err
	}
	if s.Catalog == nil {
		if refresh {
			return mcp.Server{}, Status{}, domain.Violation("the MCP gateway is off: set mcp.enabled in the configuration")
		}
		return srv, Status{}, nil
	}
	if refresh {
		return srv, s.Catalog.Refresh(ctx, srv), nil
	}
	st, _ := s.Catalog.Status(srv)
	return srv, st, nil
}

// check validates a server as the client will use it.
func (s *Servers) check(srv *mcp.Server) error {
	if err := srv.Validate(); err != nil {
		return err
	}
	if !s.AllowPrivateNetworks && strings.HasPrefix(strings.ToLower(srv.URL), "http:") {
		return domain.Invalid("url", "must be https unless the configuration sets mcp.allow_private_networks")
	}
	return nil
}

// detail is what the audit log keeps of a server: no secrets.
func detail(srv mcp.Server) map[string]any {
	return map[string]any{"name": srv.Name, "url": srv.URL, "enabled": srv.Enabled, "has_token": srv.Token != "",
		"headers": slices.Sorted(maps.Keys(srv.Headers)), "rpm": srv.RPM, "log_arguments": srv.LogArguments}
}
