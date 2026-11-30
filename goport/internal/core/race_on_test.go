//go:build race

package core

// underRace is true when the tests run with the race detector. The comparison tests are single-
// threaded and ten times slower under it, so they then check a sample; CI also runs them in full
// without the race detector.
const underRace = true
