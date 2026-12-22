package mcp

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/weir/internal/domain"
)

func TestServerValidate(t *testing.T) {
	good := func() Server { return Server{Name: "git-hub1", URL: "https://mcp.example.com/mcp?x=1"} }
	for name, change := range map[string]func(*Server){
		"plain":   func(*Server) {},
		"one":     func(s *Server) { s.Name = "a" },
		"token":   func(s *Server) { s.Token = "abc.def" },
		"headers": func(s *Server) { s.Headers = map[string]string{"authorization": "Basic eA==", "X-Api-Key": "k"} },
		"limits":  func(s *Server) { s.TimeoutMillis, s.MaxResult, s.RPM = 600000, MaxResultBytes, 10 },
	} {
		s := good()
		change(&s)
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, change := range map[string]func(*Server){
		"no name":        func(s *Server) { s.Name = "" },
		"upper case":     func(s *Server) { s.Name = "GitHub" },
		"underscore":     func(s *Server) { s.Name = "git_hub" },
		"hyphen at end":  func(s *Server) { s.Name = "git-" },
		"long name":      func(s *Server) { s.Name = strings.Repeat("a", 33) },
		"description":    func(s *Server) { s.Description = strings.Repeat("a", 1001) },
		"scheme":         func(s *Server) { s.URL = "file:///etc/passwd" },
		"no host":        func(s *Server) { s.URL = "https:///mcp" },
		"userinfo":       func(s *Server) { s.URL = "https://u:p@example.com" },
		"fragment":       func(s *Server) { s.URL = "https://example.com/#a" },
		"token":          func(s *Server) { s.Token = "a\r\nX: y" },
		"header name":    func(s *Server) { s.Headers = map[string]string{"a b": "c"} },
		"header value":   func(s *Server) { s.Headers = map[string]string{"X-A": "c\n"} },
		"reserved":       func(s *Server) { s.Headers = map[string]string{"host": "c"} },
		"protocol":       func(s *Server) { s.Headers = map[string]string{"mcp-session-id": "c"} },
		"twice":          func(s *Server) { s.Headers = map[string]string{"X-A": "c", "x-a": "d"} },
		"two credential": func(s *Server) { s.Token, s.Headers = "t", map[string]string{"Authorization": "d"} },
		"timeout":        func(s *Server) { s.TimeoutMillis = 600001 },
		"result":         func(s *Server) { s.MaxResult = -1 },
		"rpm":            func(s *Server) { s.RPM = -1 },
	} {
		s := good()
		change(&s)
		if err := s.Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := Server{}
	if s.Timeout(time.Second) != time.Second {
		t.Error("default timeout")
	}
}

func TestGrant(t *testing.T) {
	for _, bad := range [][]string{nil, {"*", "a"}, {"a", "a"}, {"a b"}, {""}, {strings.Repeat("a", 129)}, slices.Repeat([]string{"a"}, MaxTools+1)} {
		if err := (&Grant{Tools: bad}).Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%v accepted", bad[:min(len(bad), 3)])
		}
	}
	all, some := Grant{Tools: []string{"*"}}, Grant{Tools: []string{"read", "a.b"}}
	if all.Validate() != nil || some.Validate() != nil || !all.Allows("x") || !some.Allows("read") || some.Allows("write") || some.Allows("*") {
		t.Error("grants")
	}
}
