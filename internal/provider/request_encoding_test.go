package provider

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestParseRequestEncoding(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"", RequestEncodingOff, true},
		{"off", RequestEncodingOff, true},
		{"none", RequestEncodingOff, true},
		{"plain", RequestEncodingOff, true},
		{"default", RequestEncodingOff, true},
		{"no", RequestEncodingOff, true},
		{"gzip", RequestEncodingGzip, true},
		{" GZIP ", RequestEncodingGzip, true},
		{"zstd", RequestEncodingZstd, true},
		{"ZSTD", RequestEncodingZstd, true},
		{"br", "", false},
		{"deflate", "", false},
	} {
		got, ok := ParseRequestEncoding(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseRequestEncoding(%q) = (%q, %v), want (%q, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestOutboundRequestEncoding(t *testing.T) {
	for _, c := range []struct {
		name string
		p    Provider
		want string
	}{
		{"keyed gzip", Provider{ID: "relay", Key: "k", Responses: "https://x.example", RequestEncoding: "gzip"}, "gzip"},
		{"keyed zstd", Provider{ID: "relay", Key: "k", Chat: "https://x.example/v1", RequestEncoding: "zstd"}, "zstd"},
		{"default off", Provider{ID: "relay", Key: "k", Chat: "https://x.example/v1"}, ""},
		{"no endpoint", Provider{ID: "relay", Key: "k", RequestEncoding: "gzip"}, ""},
		{"signed-in account", Provider{ID: "codex", Account: &Account{}, Responses: "https://x.example", RequestEncoding: "gzip"}, ""},
		{"remote magpie", Provider{ID: "office", Preset: "remote-magpie", Chat: "https://office.example/v1", RequestEncoding: "gzip"}, ""},
		{"bedrock sigv4", Provider{ID: "bedrock", Preset: "bedrock", AccessKeyID: "AKIA1", SecretAccessKey: "SK1", Anthropic: "https://bedrock-runtime.us-east-1.amazonaws.com", RequestEncoding: "gzip"}, ""},
		{"invalid value", Provider{ID: "relay", Key: "k", Chat: "https://x.example/v1", RequestEncoding: "br"}, ""},
	} {
		if got := c.p.OutboundRequestEncoding(); got != c.want {
			t.Errorf("%s: OutboundRequestEncoding = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCompressRequest(t *testing.T) {
	plain := []byte(`{"model":"gpt-6.1-sol","input":"` + strings.Repeat("hello world ", 1000) + `"}`)

	t.Run("gzip", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
		req.Header.Set("Content-Type", "application/json")
		sent, ok := CompressRequest(req, plain, RequestEncodingGzip)
		if !ok {
			t.Fatal("expected gzip compression")
		}
		if sent >= len(plain) || int64(sent) != req.ContentLength {
			t.Fatalf("sent=%d contentLength=%d plain=%d", sent, req.ContentLength, len(plain))
		}
		if got := req.Header.Get("Content-Encoding"); got != "gzip" {
			t.Fatalf("Content-Encoding=%q, want gzip", got)
		}
		wire, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		gr, err := gzip.NewReader(bytes.NewReader(wire))
		if err != nil {
			t.Fatal(err)
		}
		defer gr.Close()
		decoded, err := io.ReadAll(gr)
		if err != nil || !bytes.Equal(decoded, plain) {
			t.Fatalf("decoded mismatch: err=%v len=%d", err, len(decoded))
		}
	})

	t.Run("zstd", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
		req.Header.Set("Content-Type", "application/json")
		sent, ok := CompressRequest(req, plain, RequestEncodingZstd)
		if !ok {
			t.Fatal("expected zstd compression")
		}
		if sent >= len(plain) || int64(sent) != req.ContentLength {
			t.Fatalf("sent=%d contentLength=%d plain=%d", sent, req.ContentLength, len(plain))
		}
		if got := req.Header.Get("Content-Encoding"); got != "zstd" {
			t.Fatalf("Content-Encoding=%q, want zstd", got)
		}
		wire, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := zstd.NewReader(bytes.NewReader(wire))
		if err != nil {
			t.Fatal(err)
		}
		defer zr.Close()
		decoded, err := io.ReadAll(zr)
		if err != nil || !bytes.Equal(decoded, plain) {
			t.Fatalf("decoded mismatch: err=%v len=%d", err, len(decoded))
		}
	})

	t.Run("skips small, multipart, already encoded, non-POST, incompressible", func(t *testing.T) {
		small := []byte(`{"model":"m","input":"hi"}`)
		req, _ := http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
		if sent, ok := CompressRequest(req, small, RequestEncodingGzip); ok || sent != len(small) {
			t.Fatalf("small body compressed: sent=%d ok=%v", sent, ok)
		}

		req, _ = http.NewRequest(http.MethodGet, "https://x.example/responses", nil)
		if sent, ok := CompressRequest(req, plain, RequestEncodingGzip); ok || sent != len(plain) {
			t.Fatalf("GET compressed: sent=%d ok=%v", sent, ok)
		}

		req, _ = http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
		req.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
		if sent, ok := CompressRequest(req, plain, RequestEncodingGzip); ok || sent != len(plain) {
			t.Fatalf("multipart compressed: sent=%d ok=%v", sent, ok)
		}

		req, _ = http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
		req.Header.Set("Content-Encoding", "gzip")
		if sent, ok := CompressRequest(req, plain, RequestEncodingGzip); ok || sent != len(plain) {
			t.Fatalf("already-encoded compressed: sent=%d ok=%v", sent, ok)
		}

		incompressible := make([]byte, 8192)
		if _, err := rand.Read(incompressible); err != nil {
			t.Fatal(err)
		}
		req, _ = http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
		if sent, ok := CompressRequest(req, incompressible, RequestEncodingGzip); ok || sent != len(incompressible) {
			t.Fatalf("incompressible body should stay plain: sent=%d ok=%v", sent, ok)
		}
	})

	t.Run("concurrent gzip safe", func(t *testing.T) {
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, _ := http.NewRequest(http.MethodPost, "https://x.example/responses", nil)
				if _, ok := CompressRequest(req, plain, RequestEncodingGzip); !ok {
					t.Errorf("concurrent gzip failed")
				}
			}()
		}
		wg.Wait()
	})
}
