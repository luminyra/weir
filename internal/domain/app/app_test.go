package app_test

import (
	"errors"
	"testing"

	"github.com/luminyra/weir/internal/config"
	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/app"
)

// An application links to an app of the ward that weir trusts, so every
// issuer that the configuration takes, the link takes too.
func TestApplicationTakesTheIssuersOfTheConfiguration(t *testing.T) {
	for issuer, ok := range map[string]bool{
		"https://auth.example.com":                true,
		"http://localhost:8080":                   true,
		"http://127.0.0.1:8080":                   true,
		"http://[::1]:8080":                       true,
		"http://auth.localhost:8080":              true,
		"http://auth.example.com":                 false,
		"http://localhost.example":                false,
		"http://[2001:db8::1%25x.localhost]:8080": false,
		"ftp://auth.example.com":                  false,
	} {
		link := app.Application{Name: "scribe", AllowedProviders: []string{"*"}, WardIssuer: issuer, WardAppID: "scribe"}.Validate()
		if (link == nil) != ok || link != nil && !errors.Is(link, domain.ErrInvalid) {
			t.Errorf("a link to %s: %v, want ok %v", issuer, link, ok)
		}
		ward := config.Ward{Issuer: issuer, Apps: []string{"scribe"}, AdminRoles: []string{"weir.admin"}}
		ward.Webhook.Path = "/hooks/ward"
		if set := ward.Validate(); (set == nil) != ok {
			t.Errorf("ward.issuer = %s: %v, want ok %v", issuer, set, ok)
		}
	}
	for _, issuer := range []string{"https://ops@auth.example.com", "https://auth.example.com?a=b", "https://auth.example.com#a"} {
		if (app.Application{Name: "scribe", WardIssuer: issuer, WardAppID: "scribe"}).Validate() == nil {
			t.Errorf("a link to %s is taken", issuer)
		}
	}
}
