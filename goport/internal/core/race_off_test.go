//go:build !race

package core

// underRace is false in a normal test run (see race_on_test.go).
const underRace = false
