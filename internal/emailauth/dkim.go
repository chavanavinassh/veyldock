// Package emailauth implements pure-Go stdlib DKIM signing & verification,
// SPF evaluation, and DMARC alignment checks with zero external dependencies.
package emailauth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DefaultDKIMSelector is used when no custom selector is specified for a domain.
const DefaultDKIMSelector = "veyldock"

// DKIMKeypair holds a generated 2048-bit RSA keypair and formatted DNS TXT value.
type DKIMKeypair struct {
	Selector        string
	Domain          string
	PrivateKeyPEM   string
	PublicKeyBase64 string
	TXTRecord       string
	CreatedAt       time.Time
}

// DKIMResult reports the outcome of verifying DKIM-Signature headers on incoming mail.
type DKIMResult struct {
	Status   string `json:"status"` // "pass", "fail", "none", "permerror", "temperror"
	Domain   string `json:"domain,omitempty"`
	Selector string `json:"selector,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// GenerateDKIMKeypair creates a fresh 2048-bit RSA DKIM keypair and returns the
// PKCS#8 PEM private key together with the base64-encoded PKIX public key TXT value.
func GenerateDKIMKeypair(selector, domainName string) (*DKIMKeypair, error) {
	sel := NormalizeSelector(selector)
	dom := strings.ToLower(strings.TrimSpace(domainName))
	if dom == "" {
		return nil, errors.New("dkim: domain is required")
	}

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("dkim: generate RSA key: %w", err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("dkim: marshal private key: %w", err)
	}
	privPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: privDER,
	}))

	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("dkim: marshal public key: %w", err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pubDER)

	return &DKIMKeypair{
		Selector:        sel,
		Domain:          dom,
		PrivateKeyPEM:   privPEM,
		PublicKeyBase64: pubB64,
		TXTRecord:       FormatDKIMTXTRecord(pubB64),
		CreatedAt:       time.Now().UTC(),
	}, nil
}

// NormalizeSelector validates/normalizes a DKIM DNS selector label.
func NormalizeSelector(selector string) string {
	s := strings.ToLower(strings.TrimSpace(selector))
	if s == "" {
		return DefaultDKIMSelector
	}
	var out strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			out.WriteRune(r)
		}
	}
	res := strings.Trim(out.String(), "-_")
	if res == "" || len(res) > 63 {
		return DefaultDKIMSelector
	}
	return res
}

// FormatDKIMTXTRecord formats a DKIM public key DNS TXT record value.
func FormatDKIMTXTRecord(pubKeyBase64 string) string {
	clean := strings.TrimSpace(pubKeyBase64)
	if clean == "" {
		return ""
	}
	return "v=DKIM1; k=rsa; p=" + clean
}

// SignMessage prepends a RFC 6376 RSA-SHA256 relaxed/relaxed DKIM-Signature header
// to an RFC 5322 message and returns the signed raw wire bytes.
func SignMessage(raw []byte, domainName, selector, privateKeyPEM string) ([]byte, error) {
	priv, err := parseRSAPrivateKeyPEM(privateKeyPEM)
	if err != nil {
		return nil, err
	}
	dom := strings.ToLower(strings.TrimSpace(domainName))
	if dom == "" {
		return nil, errors.New("dkim: signing domain is required")
	}
	sel := NormalizeSelector(selector)

	rawCRLF := normalizeCRLFBytes(raw)
	headers, body := splitHeaderAndBody(rawCRLF)

	// Canonicalize body ("relaxed") and compute base64 SHA-256 hash.
	canonBody := canonicalizeBodyRelaxed(body)
	bhSum := sha256.Sum256(canonBody)
	bhB64 := base64.StdEncoding.EncodeToString(bhSum[:])

	// Sign key identifying/content headers that are present (bottom-up per RFC 6376).
	wantHeaders := []string{
		"from", "to", "cc", "reply-to", "subject", "date",
		"message-id", "in-reply-to", "references", "mime-version", "content-type",
	}
	present := make(map[string]bool)
	for _, h := range headers {
		present[strings.ToLower(h.name)] = true
	}

	var signedNames []string
	for _, target := range wantHeaders {
		if present[target] {
			signedNames = append(signedNames, target)
		}
	}
	if len(signedNames) == 0 {
		return nil, errors.New("dkim: message contains no signable headers")
	}

	// Build signing canonical header stream bottom-up for duplicated headers.
	usedIndices := make(map[int]bool)
	var signStream bytes.Buffer
	for _, target := range signedNames {
		for i := len(headers) - 1; i >= 0; i-- {
			if usedIndices[i] {
				continue
			}
			if strings.EqualFold(headers[i].name, target) {
				usedIndices[i] = true
				signStream.WriteString(canonicalizeHeaderRelaxed(headers[i].name, headers[i].rawValue))
				signStream.WriteString("\r\n")
				break
			}
		}
	}

	now := time.Now().UTC().Unix()
	stub := fmt.Sprintf(
		"v=1; a=rsa-sha256; c=relaxed/relaxed; d=%s; s=%s; t=%d; bh=%s; h=%s; b=",
		dom, sel, now, bhB64, strings.Join(signedNames, ":"),
	)

	// Per RFC 6376 §3.7, DKIM-Signature itself is hashed without trailing CRLF.
	signStream.WriteString(canonicalizeHeaderRelaxed("DKIM-Signature", " "+stub))

	digest := sha256.Sum256(signStream.Bytes())
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		return nil, fmt.Errorf("dkim: RSA sign failed: %w", err)
	}
	sigB64 := base64.StdEncoding.EncodeToString(sig)

	headerLine := formatDKIMSignatureHeader(dom, sel, now, bhB64, strings.Join(signedNames, ":"), sigB64)
	var out bytes.Buffer
	out.Grow(len(headerLine) + len(rawCRLF))
	out.WriteString(headerLine)
	out.Write(rawCRLF)
	return out.Bytes(), nil
}

func formatDKIMSignatureHeader(dom, sel string, ts int64, bh, hList, sigB64 string) string {
	var b strings.Builder
	b.WriteString("DKIM-Signature: v=1; a=rsa-sha256; c=relaxed/relaxed;\r\n")
	b.WriteString(fmt.Sprintf("\td=%s; s=%s; t=%d;\r\n", dom, sel, ts))
	b.WriteString(fmt.Sprintf("\tbh=%s;\r\n", bh))
	b.WriteString(fmt.Sprintf("\th=%s;\r\n", hList))
	b.WriteString("\tb=")
	for i := 0; i < len(sigB64); i += 64 {
		if i > 0 {
			b.WriteString("\r\n\t ")
		}
		end := i + 64
		if end > len(sigB64) {
			end = len(sigB64)
		}
		b.WriteString(sigB64[i:end])
	}
	b.WriteString("\r\n")
	return b.String()
}

// VerifyDKIM verifies all DKIM-Signature headers in raw using resolver's TXT lookups.
func VerifyDKIM(ctx context.Context, raw []byte, resolver DNSResolver) DKIMResult {
	if resolver == nil {
		resolver = DefaultDNSResolver{}
	}
	rawCRLF := normalizeCRLFBytes(raw)
	headers, body := splitHeaderAndBody(rawCRLF)

	var sigHeaders []rawHeader
	for _, h := range headers {
		if strings.EqualFold(h.name, "dkim-signature") {
			sigHeaders = append(sigHeaders, h)
		}
	}
	if len(sigHeaders) == 0 {
		return DKIMResult{Status: "none", Reason: "no DKIM-Signature header"}
	}

	firstFailure := DKIMResult{}
	for _, sh := range sigHeaders {
		res := verifySingleDKIMSignature(ctx, headers, body, sh, resolver)
		if res.Status == "pass" {
			return res
		}
		if firstFailure.Status == "" {
			firstFailure = res
		}
	}
	if firstFailure.Status == "" {
		return DKIMResult{Status: "none"}
	}
	return firstFailure
}

func verifySingleDKIMSignature(
	ctx context.Context,
	headers []rawHeader,
	body []byte,
	sigHeader rawHeader,
	resolver DNSResolver,
) DKIMResult {
	tags := parseTagValueList(sigHeader.rawValue)
	ver := tags["v"]
	if ver != "1" {
		return DKIMResult{Status: "permerror", Reason: "unsupported DKIM version"}
	}
	sigDomain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(tags["d"]), "."))
	selector := strings.TrimSpace(tags["s"])
	alg := strings.ToLower(strings.TrimSpace(tags["a"]))
	bhTag := stripWhitespace(tags["bh"])
	bTag := stripWhitespace(tags["b"])
	hTag := tags["h"]

	if sigDomain == "" || selector == "" || bhTag == "" || bTag == "" || hTag == "" {
		return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "missing required DKIM tags"}
	}
	if alg == "" {
		alg = "rsa-sha256"
	}
	if alg != "rsa-sha256" && alg != "rsa-sha1" {
		return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "unsupported algorithm " + alg}
	}

	if expStr := strings.TrimSpace(tags["x"]); expStr != "" {
		if expUnix, err := strconv.ParseInt(expStr, 10, 64); err == nil {
			if time.Now().UTC().Unix() > expUnix {
				return DKIMResult{Status: "fail", Domain: sigDomain, Selector: selector, Reason: "signature expired"}
			}
		}
	}

	// Canonicalization c=header/body (defaults to simple/simple per RFC 6376)
	cSpec := strings.ToLower(strings.TrimSpace(tags["c"]))
	hdrCanon, bodyCanon := "simple", "simple"
	if cSpec != "" {
		parts := strings.SplitN(cSpec, "/", 2)
		if parts[0] != "" {
			hdrCanon = parts[0]
		}
		if len(parts) == 2 && parts[1] != "" {
			bodyCanon = parts[1]
		}
	}

	var canonBody []byte
	switch bodyCanon {
	case "relaxed":
		canonBody = canonicalizeBodyRelaxed(body)
	case "simple":
		canonBody = canonicalizeBodySimple(body)
	default:
		return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "unsupported body canonicalization"}
	}

	if lStr := strings.TrimSpace(tags["l"]); lStr != "" {
		if limit, err := strconv.Atoi(lStr); err == nil && limit >= 0 {
			if limit > len(canonBody) {
				return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "body shorter than l= tag"}
			}
			canonBody = canonBody[:limit]
		}
	}

	var computedBH []byte
	var hashAlgo crypto.Hash
	if alg == "rsa-sha256" {
		s := sha256.Sum256(canonBody)
		computedBH = s[:]
		hashAlgo = crypto.SHA256
	} else {
		s := sha1.Sum(canonBody)
		computedBH = s[:]
		hashAlgo = crypto.SHA1
	}

	expectedBH, err := base64.StdEncoding.DecodeString(bhTag)
	if err != nil {
		return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "malformed bh tag"}
	}
	if !bytes.Equal(computedBH, expectedBH) {
		return DKIMResult{Status: "fail", Domain: sigDomain, Selector: selector, Reason: "body hash mismatch"}
	}

	// Lookup DNS TXT record at <selector>._domainkey.<d>
	qDomain := selector + "._domainkey." + sigDomain
	txts, dnsErr := resolver.LookupTXT(ctx, qDomain)
	if dnsErr != nil || len(txts) == 0 {
		if isTemporaryDNSError(dnsErr) {
			return DKIMResult{Status: "temperror", Domain: sigDomain, Selector: selector, Reason: "DNS temporary error"}
		}
		return DKIMResult{Status: "fail", Domain: sigDomain, Selector: selector, Reason: "DKIM public key record not found"}
	}

	pubKey, keyErr := extractDKIMPublicKey(txts)
	if keyErr != nil {
		return DKIMResult{Status: "fail", Domain: sigDomain, Selector: selector, Reason: keyErr.Error()}
	}

	// Reconstruct signed header stream matching h= tag bottom-up.
	signedNames := strings.Split(hTag, ":")
	usedIndices := make(map[int]bool)
	var signStream bytes.Buffer
	for _, rawName := range signedNames {
		target := strings.ToLower(strings.TrimSpace(rawName))
		if target == "" {
			continue
		}
		for i := len(headers) - 1; i >= 0; i-- {
			if usedIndices[i] {
				continue
			}
			if strings.EqualFold(headers[i].name, target) {
				usedIndices[i] = true
				switch hdrCanon {
				case "relaxed":
					signStream.WriteString(canonicalizeHeaderRelaxed(headers[i].name, headers[i].rawValue))
				default:
					signStream.WriteString(headers[i].name)
					signStream.WriteString(":")
					signStream.WriteString(headers[i].rawValue)
				}
				signStream.WriteString("\r\n")
				break
			}
		}
	}

	// Strip only b= tag value while preserving exact header formatting/order for verification.
	blankedSigRaw := stripDKIMBValue(sigHeader.rawValue)
	switch hdrCanon {
	case "relaxed":
		signStream.WriteString(canonicalizeHeaderRelaxed(sigHeader.name, blankedSigRaw))
	case "simple":
		signStream.WriteString(sigHeader.name)
		signStream.WriteString(":")
		signStream.WriteString(blankedSigRaw)
	default:
		return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "unsupported header canonicalization"}
	}

	sigBytes, err := base64.StdEncoding.DecodeString(bTag)
	if err != nil {
		return DKIMResult{Status: "permerror", Domain: sigDomain, Selector: selector, Reason: "malformed b tag"}
	}

	var digest []byte
	if hashAlgo == crypto.SHA256 {
		s := sha256.Sum256(signStream.Bytes())
		digest = s[:]
	} else {
		s := sha1.Sum(signStream.Bytes())
		digest = s[:]
	}

	if err := rsa.VerifyPKCS1v15(pubKey, hashAlgo, digest, sigBytes); err != nil {
		return DKIMResult{Status: "fail", Domain: sigDomain, Selector: selector, Reason: "signature verification failed"}
	}
	return DKIMResult{Status: "pass", Domain: sigDomain, Selector: selector}
}

func extractDKIMPublicKey(txts []string) (*rsa.PublicKey, error) {
	for _, txt := range txts {
		if !strings.Contains(txt, "p=") {
			continue
		}
		tags := parseTagValueList(txt)
		if v := strings.TrimSpace(tags["v"]); v != "" && !strings.EqualFold(v, "DKIM1") {
			continue
		}
		if k := strings.ToLower(strings.TrimSpace(tags["k"])); k != "" && k != "rsa" {
			return nil, fmt.Errorf("unsupported key type %s", k)
		}
		pVal := stripWhitespace(tags["p"])
		if pVal == "" {
			return nil, errors.New("DKIM key revoked (empty p=)")
		}
		der, err := base64.StdEncoding.DecodeString(pVal)
		if err != nil {
			return nil, errors.New("malformed base64 public key")
		}
		if pubAny, err := x509.ParsePKIXPublicKey(der); err == nil {
			if rsaPub, ok := pubAny.(*rsa.PublicKey); ok {
				return rsaPub, nil
			}
			return nil, errors.New("non-RSA DKIM public key")
		}
		if rsaPub, err := x509.ParsePKCS1PublicKey(der); err == nil {
			return rsaPub, nil
		}
		return nil, errors.New("invalid DKIM public key encoding")
	}
	return nil, errors.New("no valid DKIM public key record")
}

// ── RFC 5322 Header/Body Helpers & Canonicalization ───────────────────────────

type rawHeader struct {
	name     string
	rawValue string // preserves folding CRLF + WSP right after ':'
}

func parseRSAPrivateKeyPEM(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemStr)))
	if block == nil {
		return nil, errors.New("dkim: invalid PEM private key")
	}
	if keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rsaKey, ok := keyAny.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errors.New("dkim: key is not RSA")
	}
	if rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return rsaKey, nil
	}
	return nil, errors.New("dkim: failed to parse RSA private key")
}

func normalizeCRLFBytes(in []byte) []byte {
	s := bytes.ReplaceAll(in, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(s, []byte("\n"), []byte("\r\n"))
}

func splitHeaderAndBody(raw []byte) ([]rawHeader, []byte) {
	idx := bytes.Index(raw, []byte("\r\n\r\n"))
	var hdrBytes, body []byte
	if idx >= 0 {
		hdrBytes = raw[:idx]
		body = raw[idx+4:]
	} else {
		hdrBytes = raw
		body = nil
	}

	lines := strings.Split(string(hdrBytes), "\r\n")
	var unfolded []string
	for _, line := range lines {
		if line == "" {
			continue
		}
		if len(unfolded) > 0 && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			unfolded[len(unfolded)-1] += "\r\n" + line
		} else {
			unfolded = append(unfolded, line)
		}
	}

	headers := make([]rawHeader, 0, len(unfolded))
	for _, entry := range unfolded {
		colon := strings.IndexByte(entry, ':')
		if colon <= 0 {
			continue
		}
		headers = append(headers, rawHeader{
			name:     entry[:colon],
			rawValue: entry[colon+1:],
		})
	}
	return headers, body
}

func canonicalizeHeaderRelaxed(name, rawValue string) string {
	lname := strings.ToLower(strings.TrimSpace(name))
	unfolded := strings.ReplaceAll(rawValue, "\r\n", " ")
	var collapsed strings.Builder
	inWSP := false
	for i := 0; i < len(unfolded); i++ {
		ch := unfolded[i]
		if ch == ' ' || ch == '\t' {
			if !inWSP {
				collapsed.WriteByte(' ')
				inWSP = true
			}
			continue
		}
		inWSP = false
		collapsed.WriteByte(ch)
	}
	val := strings.Trim(collapsed.String(), " \t")
	return lname + ":" + val
}

func canonicalizeBodyRelaxed(body []byte) []byte {
	if len(body) == 0 {
		return nil
	}
	lines := strings.Split(string(body), "\r\n")
	// Strip all empty trailing lines first.
	for len(lines) > 0 && isOnlyWSP(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return nil
	}

	var out bytes.Buffer
	for _, line := range lines {
		var lineBuf bytes.Buffer
		inWSP := false
		for i := 0; i < len(line); i++ {
			ch := line[i]
			if ch == ' ' || ch == '\t' {
				if !inWSP {
					lineBuf.WriteByte(' ')
					inWSP = true
				}
				continue
			}
			inWSP = false
			lineBuf.WriteByte(ch)
		}
		trimmed := bytes.TrimRight(lineBuf.Bytes(), " \t")
		out.Write(trimmed)
		out.WriteString("\r\n")
	}
	return out.Bytes()
}

func canonicalizeBodySimple(body []byte) []byte {
	if len(body) == 0 {
		return []byte("\r\n")
	}
	trimmed := body
	for bytes.HasSuffix(trimmed, []byte("\r\n\r\n")) {
		trimmed = trimmed[:len(trimmed)-2]
	}
	if !bytes.HasSuffix(trimmed, []byte("\r\n")) {
		out := make([]byte, len(trimmed)+2)
		copy(out, trimmed)
		out[len(trimmed)] = '\r'
		out[len(trimmed)+1] = '\n'
		return out
	}
	return trimmed
}

func isOnlyWSP(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return true
}

func parseTagValueList(raw string) map[string]string {
	out := make(map[string]string)
	unfolded := strings.ReplaceAll(raw, "\r\n", "")
	for _, part := range strings.Split(unfolded, ";") {
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(part[:eq]))
		v := strings.TrimSpace(part[eq+1:])
		out[k] = v
	}
	return out
}

func stripDKIMBValue(raw string) string {
	// Replace value of b=... tag cleanly while preserving surrounding semicolons and folds.
	lower := strings.ToLower(raw)
	searchFrom := 0
	for searchFrom < len(raw) {
		idx := strings.Index(lower[searchFrom:], "b=")
		if idx < 0 {
			break
		}
		absIdx := searchFrom + idx
		// Ensure "b=" is preceded by start, ';', or whitespace.
		if absIdx > 0 {
			prev := raw[absIdx-1]
			if prev != ';' && prev != ' ' && prev != '\t' && prev != '\r' && prev != '\n' {
				searchFrom = absIdx + 2
				continue
			}
		}
		valStart := absIdx + 2
		semi := strings.IndexByte(raw[valStart:], ';')
		if semi < 0 {
			return raw[:valStart]
		}
		return raw[:valStart] + raw[valStart+semi:]
	}
	return raw
}

func stripWhitespace(s string) string {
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
