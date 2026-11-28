package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/yetone/magpie/internal/provider"
)

func TestForwardOnceRequestEncoding(t *testing.T) {
	largeBody := []byte(`{"model":"gpt-6.1-sol","input":"` + strings.Repeat("context text ", 1000) + `"}`)

	for _, enc := range []string{provider.RequestEncodingGzip, provider.RequestEncodingZstd} {
		t.Run(enc, func(t *testing.T) {
			var mu sync.Mutex
			var gotEnc string
			var gotWire []byte

			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				gotEnc = r.Header.Get("Content-Encoding")
				gotWire = b
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"resp_1","output":[]}`))
			}))
			defer up.Close()

			s := New()
			p := provider.Provider{
				ID:              "relay",
				Name:            "Relay",
				Key:             "sk-test",
				Responses:       up.URL,
				RequestEncoding: enc,
			}
			var ub upBytes
			ctx := context.WithValue(context.Background(), upBytesKey{}, &ub)
			res, err := s.forwardOnce(ctx, p, provider.Responses, "/responses", largeBody, http.Header{"Content-Type": {"application/json"}})
			if err != nil {
				t.Fatalf("forwardOnce: %v", err)
			}
			res.Body.Close()

			mu.Lock()
			ce, wire := gotEnc, gotWire
			mu.Unlock()

			if ce != enc {
				t.Fatalf("Content-Encoding = %q, want %q", ce, enc)
			}
			if len(wire) >= len(largeBody) {
				t.Fatalf("expected compressed wire body: wire=%d plain=%d", len(wire), len(largeBody))
			}
			if ub.wire != len(wire) || ub.plain != len(largeBody) {
				t.Fatalf("upBytes = (wire=%d, plain=%d), want (%d, %d)", ub.wire, ub.plain, len(wire), len(largeBody))
			}

			var decoded []byte
			switch enc {
			case provider.RequestEncodingGzip:
				gr, err := gzip.NewReader(bytes.NewReader(wire))
				if err != nil {
					t.Fatal(err)
				}
				decoded, err = io.ReadAll(gr)
				gr.Close()
				if err != nil {
					t.Fatal(err)
				}
			case provider.RequestEncodingZstd:
				zr, err := zstd.NewReader(bytes.NewReader(wire))
				if err != nil {
					t.Fatal(err)
				}
				decoded, err = io.ReadAll(zr)
				zr.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(decoded, largeBody) {
				t.Fatalf("decompressed payload mismatch")
			}
		})
	}
}

func TestForwardOnceRequestEncodingFallback(t *testing.T) {
	largeBody := []byte(`{"model":"gpt-6.1-sol","input":"` + strings.Repeat("context text ", 1000) + `"}`)

	for _, c := range []struct {
		name       string
		status     int
		respBody   string
		passErrors bool
		wantTries  int
		wantStatus int
	}{
		{"415 retries plain", http.StatusUnsupportedMediaType, `{"error":"unsupported"}`, false, 2, http.StatusOK},
		{"501 retries plain", http.StatusNotImplemented, `{"error":"not implemented"}`, false, 2, http.StatusOK},
		{"empty 400 retries plain", http.StatusBadRequest, "", false, 2, http.StatusOK},
		{"content-encoding 400 retries plain", http.StatusBadRequest, `{"error":"unsupported Content-Encoding"}`, false, 2, http.StatusOK},
		{"semantic 400 does not retry", http.StatusBadRequest, `{"error":{"code":"model_not_found","message":"no such model"}}`, false, 1, http.StatusBadRequest},
		{"passErrors skips retry on 415", http.StatusUnsupportedMediaType, `{"error":"unsupported"}`, true, 1, http.StatusUnsupportedMediaType},
	} {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			var encodings []string
			var bodies [][]byte

			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				encodings = append(encodings, r.Header.Get("Content-Encoding"))
				bodies = append(bodies, b)
				n := len(encodings)
				mu.Unlock()
				if n == 1 {
					w.WriteHeader(c.status)
					_, _ = w.Write([]byte(c.respBody))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"resp_ok","output":[]}`))
			}))
			defer up.Close()

			s := New()
			p := provider.Provider{
				ID:              "relay",
				Name:            "Relay",
				Key:             "sk-test",
				Responses:       up.URL,
				RequestEncoding: provider.RequestEncodingGzip,
				PassErrors:      c.passErrors,
			}
			res, err := s.forwardOnce(context.Background(), p, provider.Responses, "/responses", largeBody, http.Header{"Content-Type": {"application/json"}})
			if err != nil {
				t.Fatalf("forwardOnce: %v", err)
			}
			gotBody, _ := io.ReadAll(res.Body)
			res.Body.Close()

			if res.StatusCode != c.wantStatus {
				t.Fatalf("status = %d, want %d", res.StatusCode, c.wantStatus)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(encodings) != c.wantTries {
				t.Fatalf("tries = %d (encodings=%v), want %d", len(encodings), encodings, c.wantTries)
			}
			if encodings[0] != "gzip" {
				t.Fatalf("first try Content-Encoding = %q, want gzip", encodings[0])
			}
			if c.wantTries == 2 {
				if encodings[1] != "" || !bytes.Equal(bodies[1], largeBody) {
					t.Fatalf("retry was not plain: enc=%q len=%d want=%d", encodings[1], len(bodies[1]), len(largeBody))
				}
			} else if string(gotBody) != c.respBody {
				t.Fatalf("non-retried error body altered: got=%q want=%q", string(gotBody), c.respBody)
			}
		})
	}
}
