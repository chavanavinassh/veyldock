package emailauth

import (
	"context"
	"fmt"
	"net"
	"net/mail"
	"strings"
	"time"
)

// DMARCResult holds the RFC 7489 DMARC alignment & policy evaluation.
type DMARCResult struct {
	Status string `json:"status"` // "pass", "fail", "none", "permerror", "temperror"
	Policy string `json:"policy,omitempty"`
	Domain string `json:"domain,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// IncomingAuthSummary combines SPF, DKIM, and DMARC checks plus formatted headers.
type IncomingAuthSummary struct {
	SPF                   SPFResult
	DKIM                  DKIMResult
	DMARC                 DMARCResult
	AuthenticationResults string
	ReceivedSPF           string
}

// EvaluateIncoming runs SPF, DKIM, and DMARC verification for an incoming SMTP message.
func EvaluateIncoming(
	ctx context.Context,
	remoteIP net.IP,
	heloHost, envelopeFrom, headerFrom string,
	raw []byte,
	authservID string,
	resolver DNSResolver,
) IncomingAuthSummary {
	if resolver == nil {
		resolver = DefaultDNSResolver{}
	}
	evalCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	spfRes := CheckSPF(evalCtx, remoteIP, heloHost, envelopeFrom, resolver)
	dkimRes := VerifyDKIM(evalCtx, raw, resolver)

	fromDomain := extractHeaderFromDomain(headerFrom)
	if fromDomain == "" {
		fromDomain = spfRes.Domain
	}
	dmarcRes := CheckDMARC(evalCtx, fromDomain, spfRes, dkimRes, resolver)

	if strings.TrimSpace(authservID) == "" {
		authservID = "veyldock.local"
	}

	var parts []string
	if spfRes.Status != "" {
		parts = append(parts, fmt.Sprintf("spf=%s smtp.mailfrom=%s", spfRes.Status, safeHeaderToken(spfRes.Domain, "none")))
	}
	if dkimRes.Status != "" && dkimRes.Status != "none" {
		parts = append(parts, fmt.Sprintf("dkim=%s header.d=%s header.s=%s", dkimRes.Status, safeHeaderToken(dkimRes.Domain, "none"), safeHeaderToken(dkimRes.Selector, "default")))
	} else {
		parts = append(parts, "dkim=none")
	}
	if dmarcRes.Status != "" && dmarcRes.Status != "none" {
		if dmarcRes.Policy != "" {
			parts = append(parts, fmt.Sprintf("dmarc=%s (p=%s) header.from=%s", dmarcRes.Status, dmarcRes.Policy, safeHeaderToken(dmarcRes.Domain, fromDomain)))
		} else {
			parts = append(parts, fmt.Sprintf("dmarc=%s header.from=%s", dmarcRes.Status, safeHeaderToken(dmarcRes.Domain, fromDomain)))
		}
	}

	ipStr := "unknown"
	if remoteIP != nil {
		ipStr = remoteIP.String()
	}

	return IncomingAuthSummary{
		SPF:                   spfRes,
		DKIM:                  dkimRes,
		DMARC:                 dmarcRes,
		AuthenticationResults: fmt.Sprintf("%s; %s", authservID, strings.Join(parts, "; ")),
		ReceivedSPF:           fmt.Sprintf("%s (%s: domain %s; client-ip=%s)", spfRes.Status, authservID, safeHeaderToken(spfRes.Domain, "unknown"), ipStr),
	}
}

// CheckDMARC looks up `_dmarc.<fromDomain>` (and organizational parent fallback)
// and verifies SPF/DKIM identifier alignment.
func CheckDMARC(
	ctx context.Context,
	headerFromDomain string,
	spf SPFResult,
	dkim DKIMResult,
	resolver DNSResolver,
) DMARCResult {
	if resolver == nil {
		resolver = DefaultDNSResolver{}
	}
	fromDom := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(headerFromDomain), "."))
	if fromDom == "" {
		return DMARCResult{Status: "none", Reason: "no From domain"}
	}

	txt, policyDom, err := lookupDMARCRecord(ctx, fromDom, resolver)
	if err != nil {
		if isTemporaryDNSError(err) {
			return DMARCResult{Status: "temperror", Domain: fromDom, Reason: err.Error()}
		}
		return DMARCResult{Status: "none", Domain: fromDom, Reason: "no DMARC record"}
	}
	if txt == "" {
		return DMARCResult{Status: "none", Domain: fromDom, Reason: "no DMARC record"}
	}

	tags := parseTagValueList(txt)
	policy := strings.ToLower(strings.TrimSpace(tags["p"]))
	if policy == "" {
		return DMARCResult{Status: "permerror", Domain: policyDom, Reason: "DMARC missing p= policy"}
	}
	adkim := strings.ToLower(strings.TrimSpace(tags["adkim"]))
	if adkim != "s" {
		adkim = "r"
	}
	aspf := strings.ToLower(strings.TrimSpace(tags["aspf"]))
	if aspf != "s" {
		aspf = "r"
	}

	spfAligned := spf.Status == "pass" && domainsAligned(fromDom, spf.Domain, aspf == "s")
	dkimAligned := dkim.Status == "pass" && domainsAligned(fromDom, dkim.Domain, adkim == "s")

	if spfAligned || dkimAligned {
		return DMARCResult{
			Status: "pass",
			Policy: policy,
			Domain: fromDom,
		}
	}
	return DMARCResult{
		Status: "fail",
		Policy: policy,
		Domain: fromDom,
		Reason: "neither SPF nor DKIM aligned with From domain",
	}
}

func lookupDMARCRecord(ctx context.Context, domain string, resolver DNSResolver) (string, string, error) {
	candidates := []string{domain}
	if org := orgDomainFallback(domain); org != "" && org != domain {
		candidates = append(candidates, org)
	}
	var lastErr error
	for _, dom := range candidates {
		txts, err := resolver.LookupTXT(ctx, "_dmarc."+dom)
		if err != nil {
			lastErr = err
			continue
		}
		for _, t := range txts {
			lt := strings.TrimSpace(t)
			if strings.HasPrefix(strings.ToLower(lt), "v=dmarc1") {
				return lt, dom, nil
			}
		}
	}
	return "", domain, lastErr
}

func domainsAligned(headerDom, authDom string, strict bool) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(headerDom), "."))
	a := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(authDom), "."))
	if h == "" || a == "" {
		return false
	}
	if h == a {
		return true
	}
	if strict {
		return false
	}
	// Relaxed organizational alignment: same eTLD+1 suffix when subdomains exist.
	oh := orgDomainFallback(h)
	oa := orgDomainFallback(a)
	return oh != "" && oh == oa
}

func orgDomainFallback(dom string) string {
	parts := strings.Split(strings.ToLower(strings.Trim(dom, ".")), ".")
	if len(parts) <= 2 {
		return strings.Join(parts, ".")
	}
	// Preserve common two-label public suffixes (e.g., co.uk, com.au).
	lastTwo := parts[len(parts)-2] + "." + parts[len(parts)-1]
	switch lastTwo {
	case "co.uk", "org.uk", "ac.uk", "com.au", "net.au", "org.au", "co.jp", "co.in", "com.br":
		if len(parts) >= 3 {
			return strings.Join(parts[len(parts)-3:], ".")
		}
	}
	return lastTwo
}

func extractHeaderFromDomain(headerFrom string) string {
	headerFrom = strings.TrimSpace(headerFrom)
	if headerFrom == "" {
		return ""
	}
	if addr, err := mail.ParseAddress(headerFrom); err == nil && addr.Address != "" {
		return extractEmailDomain(addr.Address)
	}
	return extractEmailDomain(headerFrom)
}

func safeHeaderToken(v, fallback string) string {
	v = strings.TrimSpace(v)
	v = strings.ReplaceAll(v, ";", "")
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	if v == "" {
		return fallback
	}
	return v
}
