package emailauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

// DNSResolver abstracts DNS lookups so verification works cleanly offline in unit tests.
type DNSResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
}

// DefaultDNSResolver delegates DNS lookups to Go's standard net.DefaultResolver.
type DefaultDNSResolver struct{}

func (DefaultDNSResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	return net.DefaultResolver.LookupTXT(ctx, name)
}

func (DefaultDNSResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

func (DefaultDNSResolver) LookupMX(ctx context.Context, name string) ([]*net.MX, error) {
	return net.DefaultResolver.LookupMX(ctx, name)
}

// SPFResult captures the result of an RFC 7208 SPF check.
type SPFResult struct {
	Status string `json:"status"` // "pass", "fail", "softfail", "neutral", "none", "temperror", "permerror"
	Domain string `json:"domain,omitempty"`
	Identity string `json:"identity,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// CheckSPF evaluates SPF for remoteIP sending with heloHost / envelopeFrom.
func CheckSPF(ctx context.Context, remoteIP net.IP, heloHost, envelopeFrom string, resolver DNSResolver) SPFResult {
	if resolver == nil {
		resolver = DefaultDNSResolver{}
	}
	identity := strings.TrimSpace(envelopeFrom)
	domain := extractEmailDomain(identity)
	if domain == "" {
		domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(heloHost), "."))
		identity = domain
	}
	if domain == "" {
		return SPFResult{Status: "none", Reason: "no SPF domain available"}
	}
	if remoteIP == nil {
		return SPFResult{Status: "none", Domain: domain, Identity: identity, Reason: "no client IP"}
	}
	if remoteIP.IsLoopback() {
		return SPFResult{Status: "pass", Domain: domain, Identity: identity, Reason: "localhost loopback"}
	}

	lookups := 0
	status, reason := evalSPFDomain(ctx, remoteIP, heloHost, domain, resolver, &lookups, 0)
	return SPFResult{
		Status:   status,
		Domain:   domain,
		Identity: identity,
		Reason:   reason,
	}
}

func evalSPFDomain(
	ctx context.Context,
	ip net.IP,
	helo, domain string,
	resolver DNSResolver,
	lookups *int,
	depth int,
) (string, string) {
	if depth > 6 {
		return "permerror", "exceeded SPF recursion limit"
	}
	txts, err := resolver.LookupTXT(ctx, domain)
	if err != nil {
		if isTemporaryDNSError(err) {
			return "temperror", err.Error()
		}
		return "none", "no SPF record"
	}

	var spfRecords []string
	for _, t := range txts {
		lt := strings.TrimSpace(t)
		if strings.EqualFold(lt, "v=spf1") || strings.HasPrefix(strings.ToLower(lt), "v=spf1 ") {
			spfRecords = append(spfRecords, lt)
		}
	}
	if len(spfRecords) == 0 {
		return "none", "no v=spf1 record found"
	}
	if len(spfRecords) > 1 {
		return "permerror", "multiple SPF records found"
	}

	terms := strings.Fields(spfRecords[0])[1:]
	var redirectDomain string

	for _, term := range terms {
		if strings.HasPrefix(strings.ToLower(term), "redirect=") {
			redirectDomain = strings.TrimSpace(term[len("redirect="):])
			continue
		}
		if strings.HasPrefix(strings.ToLower(term), "exp=") {
			continue
		}

		qualifier := '+'
		mech := term
		switch term[0] {
		case '+', '-', '~', '?':
			qualifier = rune(term[0])
			mech = term[1:]
		}
		if mech == "" {
			return "permerror", "empty SPF mechanism"
		}

		matched, evalStatus, reason := matchSPFMechanism(ctx, ip, helo, domain, mech, resolver, lookups, depth)
		if evalStatus != "" {
			return evalStatus, reason
		}
		if matched {
			return qualifierToStatus(qualifier), fmt.Sprintf("matched %s on %s", term, domain)
		}
	}

	if redirectDomain != "" {
		*lookups++
		if *lookups > 10 {
			return "permerror", "exceeded SPF DNS lookup limit (10)"
		}
		return evalSPFDomain(ctx, ip, helo, strings.ToLower(redirectDomain), resolver, lookups, depth+1)
	}
	return "neutral", "no mechanism matched"
}

func matchSPFMechanism(
	ctx context.Context,
	ip net.IP,
	helo, currentDomain, mech string,
	resolver DNSResolver,
	lookups *int,
	depth int,
) (matched bool, errStatus string, reason string) {
	lower := strings.ToLower(mech)

	switch {
	case lower == "all":
		return true, "", ""

	case strings.HasPrefix(lower, "ip4:") || strings.HasPrefix(lower, "ip6:"):
		cidr := mech[4:]
		if !strings.Contains(cidr, "/") {
			if strings.HasPrefix(lower, "ip4:") {
				cidr += "/32"
			} else {
				cidr += "/128"
			}
		}
		_, netBlock, err := net.ParseCIDR(cidr)
		if err != nil {
			return false, "permerror", "invalid CIDR " + cidr
		}
		return netBlock.Contains(ip), "", ""

	case lower == "a" || strings.HasPrefix(lower, "a:") || strings.HasPrefix(lower, "a/"):
		*lookups++
		if *lookups > 10 {
			return false, "permerror", "exceeded SPF DNS lookup limit (10)"
		}
		target, v4Mask, v6Mask := parseDomainAndMasks(currentDomain, mech[1:])
		addrs, err := resolver.LookupIPAddr(ctx, target)
		if err != nil {
			return false, "", ""
		}
		for _, a := range addrs {
			if ipMatchesWithMasks(ip, a.IP, v4Mask, v6Mask) {
				return true, "", ""
			}
		}
		return false, "", ""

	case lower == "mx" || strings.HasPrefix(lower, "mx:") || strings.HasPrefix(lower, "mx/"):
		*lookups++
		if *lookups > 10 {
			return false, "permerror", "exceeded SPF DNS lookup limit (10)"
		}
		target, v4Mask, v6Mask := parseDomainAndMasks(currentDomain, mech[2:])
		mxs, err := resolver.LookupMX(ctx, target)
		if err != nil {
			return false, "", ""
		}
		for _, mx := range mxs {
			host := strings.TrimSuffix(mx.Host, ".")
			addrs, err := resolver.LookupIPAddr(ctx, host)
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if ipMatchesWithMasks(ip, a.IP, v4Mask, v6Mask) {
					return true, "", ""
				}
			}
		}
		return false, "", ""

	case strings.HasPrefix(lower, "include:"):
		*lookups++
		if *lookups > 10 {
			return false, "permerror", "exceeded SPF DNS lookup limit (10)"
		}
		incDom := strings.ToLower(strings.TrimSpace(mech[len("include:"):]))
		st, rsn := evalSPFDomain(ctx, ip, helo, incDom, resolver, lookups, depth+1)
		switch st {
		case "pass":
			return true, "", ""
		case "temperror":
			return false, "temperror", rsn
		case "none", "permerror":
			return false, "permerror", "include " + incDom + " failed: " + rsn
		default:
			return false, "", ""
		}

	case strings.HasPrefix(lower, "exists:"):
		*lookups++
		if *lookups > 10 {
			return false, "permerror", "exceeded SPF DNS lookup limit (10)"
		}
		target := strings.TrimSpace(mech[len("exists:"):])
		addrs, err := resolver.LookupIPAddr(ctx, target)
		return err == nil && len(addrs) > 0, "", ""

	default:
		// Ignore unknown/ptr cleanly without failing legitimate mail on ptr deprecation.
		return false, "", ""
	}
}

func parseDomainAndMasks(defaultDom, rest string) (domain string, v4Bits, v6Bits int) {
	domain = defaultDom
	v4Bits, v6Bits = 32, 128
	if rest == "" {
		return
	}
	if strings.HasPrefix(rest, ":") {
		rest = rest[1:]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			domain = strings.TrimSpace(rest[:slash])
			parseMaskPair(rest[slash+1:], &v4Bits, &v6Bits)
		} else if strings.TrimSpace(rest) != "" {
			domain = strings.TrimSpace(rest)
		}
		return
	}
	if strings.HasPrefix(rest, "/") {
		parseMaskPair(rest[1:], &v4Bits, &v6Bits)
	}
	return
}

func parseMaskPair(s string, v4, v6 *int) {
	parts := strings.Split(s, "//")
	if parts[0] != "" {
		var n int
		if _, err := fmt.Sscanf(parts[0], "%d", &n); err == nil && n >= 0 && n <= 32 {
			*v4 = n
		}
	}
	if len(parts) > 1 && parts[1] != "" {
		var n int
		if _, err := fmt.Sscanf(parts[1], "%d", &n); err == nil && n >= 0 && n <= 128 {
			*v6 = n
		}
	}
}

func ipMatchesWithMasks(clientIP, hostIP net.IP, v4Bits, v6Bits int) bool {
	if c4, h4 := clientIP.To4(), hostIP.To4(); c4 != nil && h4 != nil {
		mask := net.CIDRMask(v4Bits, 32)
		return c4.Mask(mask).Equal(h4.Mask(mask))
	}
	if c16, h16 := clientIP.To16(), hostIP.To16(); c16 != nil && h16 != nil && clientIP.To4() == nil && hostIP.To4() == nil {
		mask := net.CIDRMask(v6Bits, 128)
		return c16.Mask(mask).Equal(h16.Mask(mask))
	}
	return false
}

func qualifierToStatus(q rune) string {
	switch q {
	case '+':
		return "pass"
	case '-':
		return "fail"
	case '~':
		return "softfail"
	case '?':
		return "neutral"
	default:
		return "neutral"
	}
}

func extractEmailDomain(addr string) string {
	addr = strings.TrimSpace(addr)
	addr = strings.Trim(addr, "<>")
	at := strings.LastIndexByte(addr, '@')
	if at < 0 || at >= len(addr)-1 {
		return ""
	}
	dom := strings.ToLower(strings.TrimSpace(addr[at+1:]))
	dom = strings.TrimSuffix(dom, ".")
	return dom
}

func isTemporaryDNSError(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.Temporary() && !dnsErr.IsNotFound
	}
	return false
}
