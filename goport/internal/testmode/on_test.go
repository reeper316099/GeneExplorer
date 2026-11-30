//go:build testmode

package testmode

import (
	"context"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// TestEveryFixtureIsServed sends every recorded request through the real network client and checks
// the fixture answers it, so URL normalisation never hides a fixture.
func TestEveryFixtureIsServed(t *testing.T) {
	s := Read(func(k string) string {
		if k == "GENEEXPLORER_TEST_MODE" {
			return "1"
		}
		return ""
	})
	s.FixturesDir = "../../../tests/fixtures/api"
	doer, err := FixtureDoer(s.FixturesDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := netclient.New(netclient.Options{Doer: doer, UserAgent: "GeneExplorer/test"})
	for key, e := range doer.(*fixtureDoer).entries {
		req := netclient.Request{URL: e.URL, Method: e.Method, Kind: netclient.Text}
		if e.Method == "POST" {
			body := ""
			req.Body = &body
		}
		_, err := c.Request(context.Background(), "t", req)
		if err != nil && e.Status == 200 {
			t.Errorf("%s: %v", key, err)
		}
	}
}

func TestRateLimitSimulation(t *testing.T) {
	if parseRateLimit(`{"urlIncludes":"orthodb","times":2,"retryAfter":"1"}`) == nil {
		t.Fatal("valid simulation rejected")
	}
	for _, bad := range []string{"", "{", `{"urlIncludes":"","times":1}`, `{"urlIncludes":"x","times":9}`} {
		if parseRateLimit(bad) != nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
