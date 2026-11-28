package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProviderSetRequestEncoding(t *testing.T) {
	p := provider.Provider{ID: "relay", Name: "Relay", Key: "k", Responses: "https://x.example"}
	for _, c := range []struct {
		v    string
		want string
	}{
		{"gzip", "gzip"},
		{"zstd", "zstd"},
		{"off", ""},
		{"none", ""},
		{"plain", ""},
	} {
		if err := applyPairs(&p, []string{"request-encoding=" + c.v}); err != nil || p.RequestEncoding != c.want {
			t.Fatalf("request-encoding=%s: err=%v, got=%q want=%q", c.v, err, p.RequestEncoding, c.want)
		}
	}
	p.RequestEncoding = "gzip"
	if err := applyPairs(&p, []string{"request-encoding=br"}); err == nil || p.RequestEncoding != "gzip" {
		t.Fatalf("request-encoding=br should fail and keep old value: err=%v got=%q", err, p.RequestEncoding)
	}
	a := provider.Provider{ID: "codex", Name: "Codex", Account: &provider.Account{}, Responses: "https://x.example"}
	if err := applyPairs(&a, []string{"request-encoding=gzip"}); err == nil || a.RequestEncoding != "" {
		t.Fatalf("account took request-encoding=gzip: err=%v got=%q", err, a.RequestEncoding)
	}
	rm := provider.Provider{ID: "office", Name: "Office", Preset: "remote-magpie", Chat: "https://office.example/v1"}
	if err := applyPairs(&rm, []string{"request-encoding=gzip"}); err == nil || rm.RequestEncoding != "" {
		t.Fatalf("remote magpie took request-encoding=gzip: err=%v got=%q", err, rm.RequestEncoding)
	}
}
