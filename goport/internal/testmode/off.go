//go:build !testmode

package testmode

import "github.com/reeper316099/GeneExplorer/goport/internal/netclient"

// Built reports whether fixture mode was compiled in (false in this build).
const Built = false

// Read always reports fixture mode as off in a normal build.
func Read(func(string) string) Settings { return Settings{} }

// FixtureDoer is not available in a normal build.
func FixtureDoer(string, *RateLimitSim) (netclient.Doer, error) { return nil, errNotBuilt }
