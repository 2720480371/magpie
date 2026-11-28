package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProviderSavePreservesAndValidatesRequestEncoding(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mux := http.NewServeMux()
	providerRoutes(mux, nil)

	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		return w
	}

	if w := post(`{"id":"relay","name":"Relay","key":"sk-1","responses":"https://relay.example","requestEncoding":"gzip"}`); w.Code != 200 {
		t.Fatalf("create with requestEncoding=gzip: %d %s", w.Code, w.Body)
	}
	p, err := provider.Find("relay")
	if err != nil || p.RequestEncoding != provider.RequestEncodingGzip {
		t.Fatalf("after create: err=%v enc=%q", err, p.RequestEncoding)
	}

	// Saving another field without requestEncoding must preserve it.
	if w := post(`{"id":"relay","name":"Relay Renamed","responses":"https://relay.example"}`); w.Code != 200 {
		t.Fatalf("update omitting requestEncoding: %d %s", w.Code, w.Body)
	}
	p, err = provider.Find("relay")
	if err != nil || p.Name != "Relay Renamed" || p.RequestEncoding != provider.RequestEncodingGzip {
		t.Fatalf("after update omitting requestEncoding: err=%v name=%q enc=%q", err, p.Name, p.RequestEncoding)
	}

	// Explicit off clears it.
	if w := post(`{"id":"relay","name":"Relay Renamed","responses":"https://relay.example","requestEncoding":"off"}`); w.Code != 200 {
		t.Fatalf("update clearing requestEncoding: %d %s", w.Code, w.Body)
	}
	p, err = provider.Find("relay")
	if err != nil || p.RequestEncoding != "" {
		t.Fatalf("after clear: err=%v enc=%q", err, p.RequestEncoding)
	}

	// Invalid encoding is refused.
	if w := post(`{"id":"relay","name":"Relay Renamed","responses":"https://relay.example","requestEncoding":"br"}`); w.Code == 200 {
		t.Fatalf("expected error on requestEncoding=br, got 200")
	}
}
