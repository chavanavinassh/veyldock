// Package service implements domain-level business services shared across HTTP and SMTP.
package service

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/emailauth"
)

// DomainService manages active custom domains (both env-configured and DB-managed)
// with an in-memory read cache for fast SMTP RCPT validation.
type DomainService struct {
	repo       domain.DomainRepository
	envDomains map[string]bool

	mu          sync.RWMutex
	byName      map[string]*domain.CustomDomain
	ordered     []*domain.CustomDomain
	defaultName string
}

// NewDomainService initializes DomainService, syncs env-configured domains into SQLite,
// and warms the in-memory domain cache.
func NewDomainService(ctx context.Context, cfg *config.Config, repo domain.DomainRepository) (*DomainService, error) {
	envSet := make(map[string]bool, len(cfg.SMTPDomains))
	for _, d := range cfg.SMTPDomains {
		envSet[strings.ToLower(strings.TrimSpace(d))] = true
	}

	s := &DomainService{
		repo:       repo,
		envDomains: envSet,
	}

	existing, err := repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("load domains: %w", err)
	}
	existingMap := make(map[string]*domain.CustomDomain, len(existing))
	hasDefault := false
	for _, d := range existing {
		existingMap[d.Domain] = d
		if d.IsDefault && d.IsEnabled {
			hasDefault = true
		}
	}

	// Ensure all env-configured domains exist in the domains table.
	for i, name := range cfg.SMTPDomains {
		if err := domain.ValidateDomain(name); err != nil {
			continue
		}
		isDef := !hasDefault && i == 0
		if err := repo.Upsert(ctx, &domain.CustomDomain{
			ID:        uuid.NewString(),
			Domain:    name,
			IsEnabled: true,
			IsDefault: isDef,
			CatchAll:  false,
			Source:    "env",
			Notes:     "Configured via environment",
		}); err != nil {
			return nil, err
		}
		if isDef {
			hasDefault = true
		}
	}

	// If user explicitly configured a non-localhost VEYLDOCK_DOMAIN and the only
	// existing default was an auto-seeded "localhost", switch default to the configured domain.
	if cfg.SMTPDomain != "localhost" {
		if defDom, ok := existingMap["localhost"]; ok && defDom.IsDefault {
			_ = repo.SetDefault(ctx, cfg.SMTPDomain)
		}
	}

	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload refreshes the in-memory cache from SQLite.
func (s *DomainService) Reload(ctx context.Context) error {
	list, err := s.repo.List(ctx)
	if err != nil {
		return err
	}
	byName := make(map[string]*domain.CustomDomain, len(list))
	var def string
	for _, d := range list {
		byName[d.Domain] = d
		if d.IsEnabled && d.IsDefault && def == "" {
			def = d.Domain
		}
	}
	if def == "" {
		for _, d := range list {
			if d.IsEnabled {
				def = d.Domain
				break
			}
		}
	}

	s.mu.Lock()
	s.byName = byName
	s.ordered = list
	s.defaultName = def
	s.mu.Unlock()
	return nil
}

// IsEnvManaged reports whether name is configured via environment variables.
func (s *DomainService) IsEnvManaged(name string) bool {
	return s.envDomains[strings.ToLower(strings.TrimSpace(name))]
}

// GetEnabled returns the active CustomDomain record for name, if enabled.
func (s *DomainService) GetEnabled(name string) (*domain.CustomDomain, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok || !d.IsEnabled {
		return nil, false
	}
	return d, true
}

// DefaultDomain returns the current default active domain.
func (s *DomainService) DefaultDomain() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.defaultName == "" {
		return "localhost"
	}
	return s.defaultName
}

// EnabledNames returns all enabled domain names (default first).
func (s *DomainService) EnabledNames() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.ordered))
	for _, d := range s.ordered {
		if d.IsEnabled {
			out = append(out, d.Domain)
		}
	}
	return out
}

// ListAll returns all configured domains.
func (s *DomainService) ListAll() []*domain.CustomDomain {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*domain.CustomDomain, len(s.ordered))
	copy(out, s.ordered)
	return out
}

// GetSigningKey returns the active DKIM selector and private key PEM for dom, if configured and enabled.
func (s *DomainService) GetSigningKey(dom string) (selector, privPEM string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, exists := s.byName[strings.ToLower(strings.TrimSpace(dom))]
	if !exists || !d.IsEnabled || !d.DKIMEnabled || d.DKIMPrivateKey == "" {
		return "", "", false
	}
	sel := d.DKIMSelector
	if sel == "" {
		sel = emailauth.DefaultDKIMSelector
	}
	return sel, d.DKIMPrivateKey, true
}

// GenerateDKIM creates (or rotates) a 2048-bit RSA DKIM keypair for name and optionally enables signing.
func (s *DomainService) GenerateDKIM(ctx context.Context, name, selector string, enable bool) (*domain.CustomDomain, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	existing, err := s.repo.FindByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("domain %q not found", name)
	}
	kp, err := emailauth.GenerateDKIMKeypair(selector, name)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpdateDKIM(ctx, name, kp.Selector, kp.PrivateKeyPEM, kp.PublicKeyBase64, enable, kp.CreatedAt); err != nil {
		return nil, err
	}
	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	updated, err := s.repo.FindByName(ctx, name)
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// SetDKIMEnabled enables or pauses DKIM signing for a domain that already has a keypair.
func (s *DomainService) SetDKIMEnabled(ctx context.Context, name string, enabled bool) (*domain.CustomDomain, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	existing, err := s.repo.FindByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, fmt.Errorf("domain %q not found", name)
	}
	if enabled && !existing.DKIMHasKey {
		return nil, fmt.Errorf("generate a DKIM keypair for %s before enabling signing", name)
	}
	if err := s.repo.SetDKIMEnabled(ctx, name, enabled); err != nil {
		return nil, err
	}
	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	return s.repo.FindByName(ctx, name)
}

// SetCatchAllUser assigns (or clears) a specific user ID to own auto-created catch-all mailboxes on dom.
func (s *DomainService) SetCatchAllUser(ctx context.Context, name, userID string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if err := s.repo.SetCatchAllUser(ctx, name, userID); err != nil {
		return err
	}
	return s.Reload(ctx)
}

// Add adds a new DB-managed domain and reloads the cache.
func (s *DomainService) Add(ctx context.Context, name string, catchAll, makeDefault bool, notes string) (*domain.CustomDomain, error) {
	name = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(name, ".")))
	if err := domain.ValidateDomain(name); err != nil {
		return nil, err
	}
	existing, err := s.repo.FindByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("domain %q already exists", name)
	}
	d := &domain.CustomDomain{
		ID:        uuid.NewString(),
		Domain:    name,
		IsEnabled: true,
		IsDefault: makeDefault,
		CatchAll:  catchAll,
		Source:    "db",
		Notes:     strings.TrimSpace(notes),
	}
	if err := s.repo.Upsert(ctx, d); err != nil {
		return nil, err
	}
	if makeDefault {
		if err := s.repo.SetDefault(ctx, name); err != nil {
			return nil, err
		}
	}
	if err := s.Reload(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

// Update modifies a domain's enabled/catch-all/default flags and reloads.
func (s *DomainService) Update(ctx context.Context, name string, enabled, catchAll, makeDefault bool, notes string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if err := s.repo.Update(ctx, name, enabled, catchAll, notes); err != nil {
		return err
	}
	if makeDefault {
		if err := s.repo.SetDefault(ctx, name); err != nil {
			return err
		}
	}
	return s.Reload(ctx)
}

// Remove deletes a DB-managed domain. Env-managed domains cannot be deleted via UI.
func (s *DomainService) Remove(ctx context.Context, name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if s.IsEnvManaged(name) {
		return fmt.Errorf("domain %q is defined in environment config and cannot be deleted (you can disable it instead)", name)
	}
	if err := s.repo.Delete(ctx, name); err != nil {
		return err
	}
	return s.Reload(ctx)
}

// DNSRecordInfo summarizes a resolved MX target host, priority, and A/AAAA IP addresses.
type DNSRecordInfo struct {
	Host      string   `json:"host"`
	Pref      uint16   `json:"pref"`
	Addresses []string `json:"addresses"`
}

// TXTDiagnostic reports live SPF or DMARC TXT inspection status and a recommended record.
type TXTDiagnostic struct {
	Found       bool     `json:"found"`
	Valid       bool     `json:"valid"`
	RecordName  string   `json:"recordName"`
	Record      string   `json:"record,omitempty"`
	Recommended string   `json:"recommended"`
	Warnings    []string `json:"warnings,omitempty"`
}

// DKIMDiagnostic reports live DKIM DNS record status compared against VeylDock's configured key.
type DKIMDiagnostic struct {
	Configured  bool     `json:"configured"`
	Enabled     bool     `json:"enabled"`
	Selector    string   `json:"selector"`
	RecordName  string   `json:"recordName"`
	Found       bool     `json:"found"`
	MatchesKey  bool     `json:"matchesKey"`
	FoundRecord string   `json:"foundRecord,omitempty"`
	Recommended string   `json:"recommended,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// DNSCheckResult contains live MX, A, SPF, DKIM, and DMARC diagnostic data for a custom domain.
type DNSCheckResult struct {
	Domain        string          `json:"domain"`
	Ready         bool            `json:"ready"`
	OutboundReady bool            `json:"outboundReady"`
	MXRecords     []DNSRecordInfo `json:"mxRecords"`
	ARecords      []string        `json:"aRecords"`
	SPF           *TXTDiagnostic  `json:"spf,omitempty"`
	DKIM          *DKIMDiagnostic `json:"dkim,omitempty"`
	DMARC         *TXTDiagnostic  `json:"dmarc,omitempty"`
	Warnings      []string        `json:"warnings"`
	CheckedAt     time.Time       `json:"checkedAt"`
}

// VerifyDNS performs a live MX, A/AAAA, SPF, DKIM, and DMARC lookup for dom.
func (s *DomainService) VerifyDNS(ctx context.Context, dom string) *DNSCheckResult {
	dom = strings.ToLower(strings.TrimSpace(dom))

	s.mu.RLock()
	domCfg := s.byName[dom]
	s.mu.RUnlock()

	selector := emailauth.DefaultDKIMSelector
	var dkimHasKey, dkimEnabled bool
	var expectedPubKey, expectedDKIMTxt string
	if domCfg != nil {
		if domCfg.DKIMSelector != "" {
			selector = domCfg.DKIMSelector
		}
		dkimHasKey = domCfg.DKIMHasKey
		dkimEnabled = domCfg.DKIMEnabled
		expectedPubKey = stripSpace(domCfg.DKIMPublicKey)
		expectedDKIMTxt = domCfg.DKIMTXTRecord
	}

	spfDiag := &TXTDiagnostic{
		RecordName:  dom,
		Recommended: "v=spf1 mx a -all",
	}
	dkimDiag := &DKIMDiagnostic{
		Configured:  dkimHasKey,
		Enabled:     dkimEnabled,
		Selector:    selector,
		RecordName:  selector + "._domainkey." + dom,
		Recommended: expectedDKIMTxt,
	}
	dmarcDiag := &TXTDiagnostic{
		RecordName:  "_dmarc." + dom,
		Recommended: "v=DMARC1; p=quarantine; adkim=r; aspf=r; pct=100",
	}

	res := &DNSCheckResult{
		Domain:    dom,
		MXRecords: []DNSRecordInfo{},
		ARecords:  []string{},
		SPF:       spfDiag,
		DKIM:      dkimDiag,
		DMARC:     dmarcDiag,
		Warnings:  []string{},
		CheckedAt: time.Now().UTC(),
	}
	if dom == "localhost" {
		res.Ready = true
		res.OutboundReady = true
		res.ARecords = []string{"127.0.0.1"}
		spfDiag.Found = true
		spfDiag.Valid = true
		spfDiag.Record = "v=spf1 ip4:127.0.0.1 -all (localhost)"
		dmarcDiag.Found = true
		dmarcDiag.Valid = true
		dmarcDiag.Record = "v=DMARC1; p=none (localhost)"
		return res
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	r := net.DefaultResolver
	mxs, mxErr := r.LookupMX(lookupCtx, dom)
	if mxErr != nil || len(mxs) == 0 {
		res.Warnings = append(res.Warnings, "No MX records found for "+dom+". Point an MX record to your mail server hostname.")
	} else {
		for _, mx := range mxs {
			host := strings.TrimSuffix(mx.Host, ".")
			addrs, _ := r.LookupHost(lookupCtx, host)
			if addrs == nil {
				addrs = []string{}
			}
			if len(addrs) == 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("MX target %s does not resolve to an A/AAAA IP address.", host))
			}
			res.MXRecords = append(res.MXRecords, DNSRecordInfo{
				Host:      host,
				Pref:      mx.Pref,
				Addresses: addrs,
			})
		}
	}

	if aAddrs, err := r.LookupHost(lookupCtx, dom); err == nil {
		res.ARecords = aAddrs
	}

	// SPF TXT lookup on apex/mail domain
	if txts, err := r.LookupTXT(lookupCtx, dom); err == nil {
		var spfRecords []string
		for _, t := range txts {
			lt := strings.TrimSpace(t)
			if strings.EqualFold(lt, "v=spf1") || strings.HasPrefix(strings.ToLower(lt), "v=spf1 ") {
				spfRecords = append(spfRecords, lt)
			}
		}
		if len(spfRecords) > 0 {
			spfDiag.Found = true
			spfDiag.Record = spfRecords[0]
			if len(spfRecords) > 1 {
				spfDiag.Warnings = append(spfDiag.Warnings, "Multiple v=spf1 records exist; SPF allows only one TXT record per domain.")
			} else if strings.Contains(spfRecords[0], "+all") {
				spfDiag.Warnings = append(spfDiag.Warnings, "SPF uses '+all' which permits anyone to spoof your domain. Use '~all' or '-all'.")
			} else {
				spfDiag.Valid = true
			}
		} else {
			spfDiag.Warnings = append(spfDiag.Warnings, "No SPF TXT record found on "+dom+".")
		}
	} else {
		spfDiag.Warnings = append(spfDiag.Warnings, "Could not query SPF TXT record for "+dom+".")
	}

	// DKIM TXT lookup at <selector>._domainkey.<dom>
	if dkimTxts, err := r.LookupTXT(lookupCtx, dkimDiag.RecordName); err == nil && len(dkimTxts) > 0 {
		for _, t := range dkimTxts {
			if strings.Contains(t, "p=") {
				dkimDiag.Found = true
				dkimDiag.FoundRecord = strings.TrimSpace(t)
				if expectedPubKey != "" {
					foundKey := extractDKIMPValue(t)
					if foundKey != "" && foundKey == expectedPubKey {
						dkimDiag.MatchesKey = true
					} else {
						dkimDiag.Warnings = append(dkimDiag.Warnings, "Published DNS DKIM p= key does not match the active VeylDock keypair.")
					}
				}
				break
			}
		}
	}
	if !dkimDiag.Found {
		if dkimHasKey {
			dkimDiag.Warnings = append(dkimDiag.Warnings, fmt.Sprintf("DKIM TXT record missing at %s. Publish the generated record in DNS.", dkimDiag.RecordName))
		} else {
			dkimDiag.Warnings = append(dkimDiag.Warnings, "No DKIM key generated yet. Click 'Generate DKIM Key' to enable outbound signing.")
		}
	}

	// DMARC TXT lookup at _dmarc.<dom>
	if dmarcTxts, err := r.LookupTXT(lookupCtx, dmarcDiag.RecordName); err == nil {
		for _, t := range dmarcTxts {
			lt := strings.TrimSpace(t)
			if strings.HasPrefix(strings.ToLower(lt), "v=dmarc1") {
				dmarcDiag.Found = true
				dmarcDiag.Record = lt
				if strings.Contains(strings.ToLower(lt), "p=") {
					dmarcDiag.Valid = true
				} else {
					dmarcDiag.Warnings = append(dmarcDiag.Warnings, "DMARC record is missing required p= policy tag.")
				}
				break
			}
		}
	}
	if !dmarcDiag.Found {
		dmarcDiag.Warnings = append(dmarcDiag.Warnings, fmt.Sprintf("No DMARC TXT record found at %s.", dmarcDiag.RecordName))
	}

	for _, mx := range res.MXRecords {
		if len(mx.Addresses) > 0 {
			res.Ready = true
			break
		}
	}
	res.OutboundReady = spfDiag.Valid && dmarcDiag.Valid && (!dkimHasKey || dkimDiag.MatchesKey) && dkimDiag.Found
	return res
}

func extractDKIMPValue(txt string) string {
	for _, part := range strings.Split(txt, ";") {
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(part[:eq]), "p") {
			return stripSpace(part[eq+1:])
		}
	}
	return ""
}

func stripSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
