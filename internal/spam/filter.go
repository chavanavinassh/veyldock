// Package spam provides inbound SMTP rate-limiting, DNSBL/RBL reputation checks,
// and optional Rspamd HTTP scanning with live configuration persistence.
package spam

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/storage"
)

// Settings controls inbound SMTP abuse & spam filtering behavior.
type Settings struct {
	RateLimitPerMin   int      `json:"rateLimitPerMin"` // 0 = disabled
	RBLMode           string   `json:"rblMode"`         // "off" | "tag" | "reject"
	RBLServers        []string `json:"rblServers"`
	RspamdURL         string   `json:"rspamdUrl"`
	RspamdPassword    string   `json:"rspamdPassword,omitempty"`
	HasRspamdPassword bool     `json:"hasRspamdPassword,omitempty"`
	RspamdRejectScore float64  `json:"rspamdRejectScore"`
}

// CheckResult holds the spam classification decision for an inbound SMTP message.
type CheckResult struct {
	Reject   bool
	IsSpam   bool
	Score    float64
	Reason   string
	Status   string // formatted X-Spam-Status header value
	MatchedRBL string
}

type ipBucket struct {
	count   int
	resetAt time.Time
}

// Filter enforces per-IP SMTP message rate limits, RBL DNS checks, and Rspamd scans.
type Filter struct {
	mu       sync.RWMutex
	settings Settings
	store    *storage.SettingsStore
	client   *http.Client
	lookup   func(ctx context.Context, host string) ([]string, error)

	rateMu  sync.Mutex
	buckets map[string]*ipBucket
}

// NewFilter creates a Filter seeded from Config and loaded from DB settings if persisted.
func NewFilter(ctx context.Context, cfg *config.Config, store *storage.SettingsStore) *Filter {
	s := Settings{
		RateLimitPerMin:   cfg.SMTPRateLimitPerMin,
		RBLMode:           cfg.SpamRBLMode,
		RBLServers:        append([]string(nil), cfg.SpamRBLServers...),
		RspamdURL:         cfg.RspamdURL,
		RspamdPassword:    cfg.RspamdPassword,
		RspamdRejectScore: cfg.RspamdRejectScore,
	}
	if s.RspamdRejectScore <= 0 {
		s.RspamdRejectScore = 15.0
	}
	if store != nil {
		if raw, ok, err := store.Get(ctx, storage.KeySpamSettings); err == nil && ok && raw != "" {
			var persisted Settings
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				s = normalizeSettings(persisted)
			}
		}
	}
	return &Filter{
		settings: normalizeSettings(s),
		store:    store,
		client:   &http.Client{Timeout: 6 * time.Second},
		lookup:   func(ctx context.Context, host string) ([]string, error) { return net.DefaultResolver.LookupHost(ctx, host) },
		buckets:  make(map[string]*ipBucket),
	}
}

// GetSettings returns current sanitized spam protection settings.
func (f *Filter) GetSettings() Settings {
	f.mu.RLock()
	defer f.mu.RUnlock()
	cp := f.settings
	cp.HasRspamdPassword = cp.RspamdPassword != ""
	cp.RspamdPassword = ""
	cp.RBLServers = append([]string(nil), f.settings.RBLServers...)
	return cp
}

// UpdateSettings validates, applies, and persists updated spam protection settings.
func (f *Filter) UpdateSettings(ctx context.Context, next Settings, keepExistingPassword bool) (Settings, error) {
	f.mu.Lock()
	if keepExistingPassword && next.RspamdPassword == "" {
		next.RspamdPassword = f.settings.RspamdPassword
	}
	norm := normalizeSettings(next)
	f.settings = norm
	f.mu.Unlock()

	if f.store != nil {
		raw, err := json.Marshal(norm)
		if err != nil {
			return f.GetSettings(), err
		}
		if err := f.store.Set(ctx, storage.KeySpamSettings, string(raw)); err != nil {
			return f.GetSettings(), err
		}
	}
	return f.GetSettings(), nil
}

// AllowIP checks whether remoteIP is within the per-minute SMTP message rate quota.
func (f *Filter) AllowIP(remoteIP net.IP) bool {
	f.mu.RLock()
	limit := f.settings.RateLimitPerMin
	f.mu.RUnlock()

	if limit <= 0 || remoteIP == nil || remoteIP.IsLoopback() {
		return true
	}
	ipKey := remoteIP.String()
	now := time.Now().UTC()

	f.rateMu.Lock()
	defer f.rateMu.Unlock()
	b, ok := f.buckets[ipKey]
	if !ok || now.After(b.resetAt) {
		f.buckets[ipKey] = &ipBucket{count: 1, resetAt: now.Add(time.Minute)}
		return true
	}
	if b.count >= limit {
		return false
	}
	b.count++
	return true
}

// CheckRBL queries configured DNSBL/RBL lists for remoteIPv4 connections.
func (f *Filter) CheckRBL(ctx context.Context, remoteIP net.IP) CheckResult {
	f.mu.RLock()
	mode := f.settings.RBLMode
	servers := append([]string(nil), f.settings.RBLServers...)
	f.mu.RUnlock()

	if mode == "off" || len(servers) == 0 || remoteIP == nil || remoteIP.IsLoopback() || remoteIP.IsPrivate() {
		return CheckResult{}
	}
	ip4 := remoteIP.To4()
	if ip4 == nil {
		return CheckResult{}
	}
	reversed := fmt.Sprintf("%d.%d.%d.%d", ip4[3], ip4[2], ip4[1], ip4[0])

	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	for _, rbl := range servers {
		host := reversed + "." + rbl
		addrs, err := f.lookup(lookupCtx, host)
		if err == nil && len(addrs) > 0 {
			return CheckResult{
				Reject:     mode == "reject",
				IsSpam:     true,
				Score:      8.0,
				MatchedRBL: rbl,
				Reason:     fmt.Sprintf("listed on DNSBL %s (%s)", rbl, addrs[0]),
				Status:     fmt.Sprintf("Yes, score=8.0 tests=RBL_%s", rbl),
			}
		}
	}
	return CheckResult{}
}

// CheckMessage runs configured RBL + Rspamd scans over incoming SMTP message bytes.
func (f *Filter) CheckMessage(ctx context.Context, remoteIP net.IP, helo, mailFrom string, rcpts []string, raw []byte) CheckResult {
	res := f.CheckRBL(ctx, remoteIP)
	if res.Reject {
		return res
	}

	f.mu.RLock()
	rspamdURL := f.settings.RspamdURL
	rspamdPass := f.settings.RspamdPassword
	rejectScore := f.settings.RspamdRejectScore
	f.mu.RUnlock()

	if rspamdURL == "" || len(raw) == 0 {
		return res
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rspamdURL+"/checkv2", bytes.NewReader(raw))
	if err != nil {
		return res
	}
	req.Header.Set("Content-Type", "message/rfc822")
	if remoteIP != nil {
		req.Header.Set("IP", remoteIP.String())
	}
	if helo != "" {
		req.Header.Set("Helo", helo)
	}
	if mailFrom != "" {
		req.Header.Set("From", mailFrom)
	}
	for _, rc := range rcpts {
		req.Header.Add("Rcpt", rc)
	}
	if rspamdPass != "" {
		req.Header.Set("Password", rspamdPass)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return res
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	var parsed struct {
		Score         float64 `json:"score"`
		RequiredScore float64 `json:"required_score"`
		Action        string  `json:"action"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return res
	}

	score := parsed.Score + res.Score
	action := strings.ToLower(strings.TrimSpace(parsed.Action))
	isReject := action == "reject" || (rejectScore > 0 && score >= rejectScore)
	isSpam := res.IsSpam || action == "add header" || action == "rewrite subject" || (parsed.RequiredScore > 0 && score >= parsed.RequiredScore)
	flag := "No"
	if isSpam {
		flag = "Yes"
	}
	return CheckResult{
		Reject:     isReject,
		IsSpam:     isSpam,
		Score:      score,
		MatchedRBL: res.MatchedRBL,
		Reason:     fmt.Sprintf("rspamd action=%s score=%s", action, strconv.FormatFloat(score, 'f', 1, 64)),
		Status:     fmt.Sprintf("%s, score=%.1f required=%.1f action=%s", flag, score, parsed.RequiredScore, action),
	}
}

func normalizeSettings(s Settings) Settings {
	if s.RateLimitPerMin < 0 {
		s.RateLimitPerMin = 0
	}
	switch strings.ToLower(strings.TrimSpace(s.RBLMode)) {
	case "tag", "reject":
		s.RBLMode = strings.ToLower(strings.TrimSpace(s.RBLMode))
	default:
		s.RBLMode = "off"
	}
	var clean []string
	seen := make(map[string]bool)
	for _, r := range s.RBLServers {
		r = strings.ToLower(strings.TrimSpace(r))
		if r != "" && !seen[r] {
			seen[r] = true
			clean = append(clean, r)
		}
	}
	s.RBLServers = clean
	s.RspamdURL = strings.TrimRight(strings.TrimSpace(s.RspamdURL), "/")
	if s.RspamdRejectScore <= 0 {
		s.RspamdRejectScore = 15.0
	}
	return s
}
