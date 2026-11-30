package netclient

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// gz compresses b once.
func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestDoubleGzipFromTheServer reproduces UniProt's double compression through the real HTTP
// transport: the server marks the body gzip but compresses it twice.
func TestDoubleGzipFromTheServer(t *testing.T) {
	want := `{"primaryAccession":"P04637"}`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			_, _ = w.Write([]byte(want))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gz(t, gz(t, []byte(want))))
	}))
	defer srv.Close()
	// The app asks for the real UniProt URL; this transport sends it to the test server instead.
	client := srv.Client()
	doer := doerFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Host = strings.TrimPrefix(srv.URL, "https://")
		return client.Do(r)
	})
	c := New(Options{Doer: doer, UserAgent: "GeneExplorer/test"})
	r, err := c.Request(context.Background(), "x", Request{URL: "https://rest.uniprot.org/uniprotkb/P04637.json", Kind: JSON})
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != want {
		t.Fatalf("text = %q", r.Text)
	}
}

func TestUnwrapGzip(t *testing.T) {
	plain := []byte(`{"a":1}`)
	if out, err := unwrapGzip(plain, 100); err != nil || !bytes.Equal(out, plain) {
		t.Fatal("plain text must pass unchanged")
	}
	if out, err := unwrapGzip(gz(t, plain), 100); err != nil || !bytes.Equal(out, plain) {
		t.Fatalf("one extra layer: %q %v", out, err)
	}
	broken := []byte{0x1f, 0x8b, 1, 2, 3}
	if out, err := unwrapGzip(broken, 100); err != nil || !bytes.Equal(out, broken) {
		t.Fatal("bytes that only look like gzip are returned as they are")
	}
	big := gz(t, bytes.Repeat([]byte("x"), 5000))
	if _, err := unwrapGzip(big, 1000); err == nil {
		t.Fatal("a compressed body may not unpack past the size limit")
	}
}
