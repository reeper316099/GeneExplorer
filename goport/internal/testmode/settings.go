// Package testmode answers API requests from RECORDED fixtures instead of the network, so end-to-end
// tests are deterministic. The code that does this only exists in builds made with
// `-tags testmode`; a normal or release build contains just the stub in off.go.
package testmode

// Settings is what a test run asked for through environment variables.
type Settings struct {
	Enabled     bool
	FixturesDir string // tests/fixtures/api
	Background  bool   // start with the window hidden so tests never steal focus
	SaveDir     string // save files here without a dialog
	DataDir     string // use this app-data folder instead of the real one
	RateLimit   *RateLimitSim
}

// RateLimitSim makes the first matching requests answer HTTP 429 with a Retry-After header.
type RateLimitSim struct {
	URLIncludes string `json:"urlIncludes"`
	Times       int    `json:"times"`
	RetryAfter  string `json:"retryAfter"`
}
