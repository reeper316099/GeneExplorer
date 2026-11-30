package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestRecordsAreUpToDate fails when tests/fixtures/records no longer matches what the Go parsers
// produce (run `go run ./cmd/devtool records` in goport/ to refresh them).
func TestRecordsAreUpToDate(t *testing.T) {
	t.Chdir(filepath.Join("..", "..")) // the tool runs from goport/
	want, err := buildRecords()
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range want {
		got, err := os.ReadFile(filepath.Join(recordsDir, name))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s is out of date; run: go run ./cmd/devtool records", name)
		}
	}
}
