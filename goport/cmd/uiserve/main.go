//go:build testmode

// Command uiserve is a TEST-ONLY server: it serves the built UI to an ordinary browser on localhost
// through internal/uiharness, answering every API request from the recorded fixtures. It exists so
// the UI can be looked at without opening a native window (which on macOS always takes focus).
//
// Run from goport/: go run -tags testmode ./cmd/uiserve -addr 127.0.0.1:34199
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/reeper316099/GeneExplorer/goport/internal/testmode"
	"github.com/reeper316099/GeneExplorer/goport/internal/uiharness"
)

// main starts the server.
func main() {
	addr := flag.String("addr", "127.0.0.1:34199", "listen address (localhost only)")
	dist := flag.String("dist", "frontend/dist", "built UI")
	fixtures := flag.String("fixtures", filepath.Join("..", "tests", "fixtures", "api"), "recorded API responses")
	flag.Parse()
	if !strings.HasPrefix(*addr, "127.0.0.1:") {
		log.Fatal("uiserve only listens on 127.0.0.1")
	}
	tmp, err := os.MkdirTemp("", "ge-uiserve-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	h, err := uiharness.New(uiharness.Options{Dist: *dist, Fixtures: *fixtures, DataDir: tmp, RateLimit: testmode.Read(os.Getenv).RateLimit})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("uiserve: http://%s (fixtures from %s)", *addr, *fixtures)
	log.Fatal(http.ListenAndServe(*addr, h.Handler))
}
