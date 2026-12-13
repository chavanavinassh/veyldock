package spam

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dml-labs/veyldock/internal/config"
)

func TestFilter_RateLimitPerIP(t *testing.T) {
	ctx := context.Background()
	cfg := &config.Config{
		SMTPRateLimitPerMin: 2,
		SpamRBLMode:         "off",
	}
	f := NewFilter(ctx, cfg, nil)

	pubIP := net.ParseIP("203.0.113.10")
	if !f.AllowIP(pubIP) || !f.AllowIP(pubIP) {
		t.Fatal("expected first two messages within per-minute limit to pass")
	}
	if f.AllowIP(pubIP) {
		t.Fatal("expected 3rd message within minute from same IP to be throttled")
	}

	// Loopback stays exempt so local mail bridges & probes work smoothly
	loop := net.ParseIP("127.0.0.1")
	for i := 0; i < 5; i++ {
		if !f.AllowIP(loop) {
			t.Fatal("expected loopback IP to stay exempt from rate limiting")
		}
	}
}

func TestFilter_CheckRBL_TagAndReject(t *testing.T) {
	ctx := context.Background()
	f := NewFilter(ctx, &config.Config{
		SpamRBLMode:    "tag",
		SpamRBLServers: []string{"zen.spamhaus.org"},
	}, nil)

	var queried string
	f.lookup = func(_ context.Context, host string) ([]string, error) {
		queried = host
		if host == "4.3.2.1.zen.spamhaus.org" {
			return []string{"127.0.0.2"}, nil
		}
		return nil, errors.New("nxdomain")
	}

	res := f.CheckRBL(ctx, net.ParseIP("1.2.3.4"))
	if queried != "4.3.2.1.zen.spamhaus.org" {
		t.Fatalf("unexpected reversed DNSBL host: %q", queried)
	}
	if !res.IsSpam || res.Reject || res.MatchedRBL != "zen.spamhaus.org" {
		t.Fatalf("expected tag-only RBL hit, got %+v", res)
	}

	if _, err := f.UpdateSettings(ctx, Settings{
		RBLMode:    "reject",
		RBLServers: []string{"zen.spamhaus.org"},
	}, true); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	res2 := f.CheckRBL(ctx, net.ParseIP("1.2.3.4"))
	if !res2.Reject || !res2.IsSpam {
		t.Fatalf("expected reject mode to block RBL hit, got %+v", res2)
	}
}

func TestFilter_RspamdScan(t *testing.T) {
	var seenPassword string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/checkv2" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		seenPassword = r.Header.Get("Password")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"score":          18.5,
			"required_score": 15.0,
			"action":         "reject",
		})
	}))
	defer srv.Close()

	ctx := context.Background()
	f := NewFilter(ctx, &config.Config{
		SpamRBLMode:       "off",
		RspamdURL:         srv.URL,
		RspamdPassword:    "rspamd-secret",
		RspamdRejectScore: 15.0,
	}, nil)

	res := f.CheckMessage(ctx, net.ParseIP("198.51.100.7"), "mx.bad.test", "spammer@bad.test", []string{"bob@example.com"}, []byte("Subject: Buy now\r\n\r\nBody"))
	if seenPassword != "rspamd-secret" {
		t.Fatalf("expected Rspamd password header, got %q", seenPassword)
	}
	if !res.Reject || !res.IsSpam || res.Score != 18.5 {
		t.Fatalf("expected Rspamd reject result, got %+v", res)
	}
}
