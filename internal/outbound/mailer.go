package outbound

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/emailauth"
	"github.com/google/uuid"
)

// Message defines an outbound email payload to deliver over an SMTP relay or Direct MX.
type Message struct {
	FromAddr     string
	FromName     string
	ReplyTo      string
	To           string
	CC           []string
	BCC          []string
	Subject      string
	TextBody     string
	HTMLBody     string
	InReplyTo    string
	References   string
	ExtraHeaders map[string]string
	Attachments  []*domain.AttachmentData
}

// DKIMConfig supplies optional per-domain RSA-SHA256 signing credentials.
type DKIMConfig struct {
	Domain        string
	Selector      string
	PrivateKeyPEM string
}

// DeliveryError wraps SMTP errors with permanent vs transient classification for retry scheduling.
type DeliveryError struct {
	Permanent bool
	Code      int
	Err       error
}

func (e *DeliveryError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *DeliveryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsPermanentError reports whether an outbound delivery error is a permanent failure (5xx / invalid syntax).
func IsPermanentError(err error) bool {
	var de *DeliveryError
	if errors.As(err, &de) {
		return de.Permanent
	}
	var tp *textproto.Error
	if errors.As(err, &tp) {
		return tp.Code >= 500 && tp.Code < 600
	}
	return false
}

func classifySMTPError(prefix string, err error) error {
	if err == nil {
		return nil
	}
	var tp *textproto.Error
	if errors.As(err, &tp) {
		return &DeliveryError{
			Permanent: tp.Code >= 500 && tp.Code < 600,
			Code:      tp.Code,
			Err:       fmt.Errorf("%s: %w", prefix, err),
		}
	}
	return &DeliveryError{
		Permanent: false,
		Err:       fmt.Errorf("%s: %w", prefix, err),
	}
}

// PreparedMessage holds validated envelope recipients, optional signed raw MIME bytes, and Message-ID.
type PreparedMessage struct {
	EnvelopeFrom string
	Recipients   []string
	MessageID    string
	RawMIME      []byte
}

// PrepareMessage validates addresses, builds RFC 5322 MIME bytes, and applies DKIM signing when configured.
func PrepareMessage(msg Message, fromOverride, defaultNameOverride string, dkim *DKIMConfig) (*PreparedMessage, error) {
	toAddrs, err := parseEmailAddrList(msg.To)
	if err != nil || len(toAddrs) == 0 {
		return nil, &DeliveryError{Permanent: true, Err: fmt.Errorf("invalid recipient address: %w", err)}
	}
	ccAddrs, err := parseEmailAddrListSlice(msg.CC)
	if err != nil {
		return nil, &DeliveryError{Permanent: true, Err: fmt.Errorf("invalid CC address: %w", err)}
	}
	bccAddrs, err := parseEmailAddrListSlice(msg.BCC)
	if err != nil {
		return nil, &DeliveryError{Permanent: true, Err: fmt.Errorf("invalid BCC address: %w", err)}
	}
	fromAddr, err := parseEmailAddr(msg.FromAddr)
	if err != nil {
		return nil, &DeliveryError{Permanent: true, Err: fmt.Errorf("invalid sender address: %w", err)}
	}

	envelopeFrom := fromAddr
	if override := strings.TrimSpace(fromOverride); override != "" {
		parsedOverride, err := parseEmailAddr(override)
		if err != nil {
			return nil, &DeliveryError{Permanent: true, Err: fmt.Errorf("invalid relay fromAddress: %w", err)}
		}
		envelopeFrom = parsedOverride
		if !strings.EqualFold(parsedOverride, fromAddr) {
			if msg.ReplyTo == "" {
				msg.ReplyTo = fromAddr
			}
			msg.FromAddr = parsedOverride
		}
	} else {
		msg.FromAddr = fromAddr
	}
	if msg.FromName == "" && strings.TrimSpace(defaultNameOverride) != "" {
		msg.FromName = strings.TrimSpace(defaultNameOverride)
	}
	msg.To = strings.Join(toAddrs, ", ")
	msg.CC = ccAddrs
	// Never include BCC addresses in wire MIME headers.
	msg.BCC = nil

	raw, msgID, err := BuildMIME(msg)
	if err != nil {
		return nil, err
	}

	if dkim != nil && dkim.PrivateKeyPEM != "" {
		signDomain := dkim.Domain
		if signDomain == "" {
			if _, dom, ok := strings.Cut(msg.FromAddr, "@"); ok {
				signDomain = dom
			}
		}
		if signed, sErr := emailauth.SignMessage(raw, signDomain, dkim.Selector, dkim.PrivateKeyPEM); sErr == nil {
			raw = signed
		}
	}

	return &PreparedMessage{
		EnvelopeFrom: envelopeFrom,
		Recipients:   uniqueEmailAddrs(toAddrs, ccAddrs, bccAddrs),
		MessageID:    msgID,
		RawMIME:      raw,
	}, nil
}

// Send delivers msg via relay using STARTTLS, implicit TLS, or plain SMTP.
func Send(ctx context.Context, relay *domain.SMTPRelay, msg Message) (string, error) {
	return SendWithDKIM(ctx, relay, nil, msg)
}

// SendWithDKIM signs (when dkim != nil) and delivers msg via relay.
func SendWithDKIM(ctx context.Context, relay *domain.SMTPRelay, dkim *DKIMConfig, msg Message) (string, error) {
	if relay == nil || !relay.Enabled || strings.TrimSpace(relay.Host) == "" {
		return "", errors.New("outbound SMTP relay is not configured or disabled")
	}
	prep, err := PrepareMessage(msg, relay.FromAddress, relay.FromName, dkim)
	if err != nil {
		return "", err
	}
	if err := SendRawViaRelay(ctx, relay, prep.EnvelopeFrom, prep.Recipients, prep.RawMIME); err != nil {
		return "", err
	}
	return prep.MessageID, nil
}

// SendRawViaRelay dispatches pre-built RFC 5322 bytes through an external SMTP relay.
func SendRawViaRelay(ctx context.Context, relay *domain.SMTPRelay, envelopeFrom string, rcpts []string, raw []byte) error {
	if relay == nil || !relay.Enabled || strings.TrimSpace(relay.Host) == "" {
		return errors.New("outbound SMTP relay is not configured or disabled")
	}
	if len(rcpts) == 0 {
		return &DeliveryError{Permanent: true, Err: errors.New("at least one recipient is required")}
	}
	port := NormalizePort(relay.Port, relay.Encryption)
	host := strings.TrimSpace(relay.Host)
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))

	client, conn, err := dialSMTP(ctx, host, addr, relay.Encryption)
	if err != nil {
		return &DeliveryError{Permanent: false, Err: err}
	}
	defer func() {
		_ = client.Close()
		_ = conn.Close()
	}()

	if relay.Username != "" {
		auth := smtp.PlainAuth("", relay.Username, relay.Password, host)
		if err := client.Auth(auth); err != nil {
			return classifySMTPError("smtp auth failed", err)
		}
	}
	if err := client.Mail(envelopeFrom); err != nil {
		return classifySMTPError("smtp MAIL FROM", err)
	}
	for _, rcpt := range rcpts {
		if err := client.Rcpt(rcpt); err != nil {
			return classifySMTPError("smtp RCPT TO ("+rcpt+")", err)
		}
	}
	wc, err := client.Data()
	if err != nil {
		return classifySMTPError("smtp DATA", err)
	}
	if _, err := wc.Write(raw); err != nil {
		_ = wc.Close()
		return &DeliveryError{Permanent: false, Err: fmt.Errorf("smtp write body: %w", err)}
	}
	if err := wc.Close(); err != nil {
		return classifySMTPError("smtp close data", err)
	}
	_ = client.Quit()
	return nil
}

// SendDirectMX delivers raw RFC 5322 bytes directly to each recipient domain's MX servers over port 25
// with opportunistic STARTTLS, grouping recipients by domain.
func SendDirectMX(ctx context.Context, heloHost, envelopeFrom string, rcpts []string, raw []byte) error {
	if len(rcpts) == 0 {
		return &DeliveryError{Permanent: true, Err: errors.New("at least one recipient is required")}
	}
	helo := strings.TrimSpace(heloHost)
	if helo == "" {
		helo = "veyldock.local"
	}

	byDomain := make(map[string][]string)
	var domainOrder []string
	for _, r := range rcpts {
		_, dom, ok := strings.Cut(strings.ToLower(strings.TrimSpace(r)), "@")
		if !ok || dom == "" {
			return &DeliveryError{Permanent: true, Err: fmt.Errorf("invalid recipient %q", r)}
		}
		if _, exists := byDomain[dom]; !exists {
			domainOrder = append(domainOrder, dom)
		}
		byDomain[dom] = append(byDomain[dom], r)
	}

	var firstErr error
	for _, targetDomain := range domainOrder {
		if err := deliverToDomainMX(ctx, helo, targetDomain, envelopeFrom, byDomain[targetDomain], raw); err != nil {
			if IsPermanentError(err) {
				return err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func deliverToDomainMX(ctx context.Context, heloHost, targetDomain, envelopeFrom string, rcpts []string, raw []byte) error {
	mxCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	mxs, err := net.DefaultResolver.LookupMX(mxCtx, targetDomain)
	cancel()

	var hosts []string
	if err == nil && len(mxs) > 0 {
		sort.Slice(mxs, func(i, j int) bool { return mxs[i].Pref < mxs[j].Pref })
		for _, mx := range mxs {
			h := strings.TrimSuffix(strings.TrimSpace(mx.Host), ".")
			if h != "" && h != "." {
				hosts = append(hosts, h)
			}
		}
	}
	if len(hosts) == 0 {
		// RFC 5321 §5.1 fallback to implicit MX on target domain host
		hosts = []string{targetDomain}
	}

	var lastErr error
	for _, mxHost := range hosts {
		err := sendToSingleMXHost(ctx, heloHost, mxHost, envelopeFrom, rcpts, raw)
		if err == nil {
			return nil
		}
		lastErr = err
		if IsPermanentError(err) {
			return err
		}
	}
	if lastErr == nil {
		return &DeliveryError{Permanent: false, Err: fmt.Errorf("no reachable MX host for %s", targetDomain)}
	}
	return lastErr
}

func sendToSingleMXHost(ctx context.Context, heloHost, mxHost, envelopeFrom string, rcpts []string, raw []byte) error {
	addr := net.JoinHostPort(mxHost, "25")
	dialer := &net.Dialer{Timeout: 15 * time.Second}

	attempt := func(trySTARTTLS, insecureTLS bool) (error, bool) {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return &DeliveryError{Permanent: false, Err: fmt.Errorf("dial MX %s: %w", mxHost, err)}, false
		}
		_ = conn.SetDeadline(time.Now().Add(45 * time.Second))
		client, err := smtp.NewClient(conn, mxHost)
		if err != nil {
			_ = conn.Close()
			return classifySMTPError("MX banner "+mxHost, err), false
		}
		defer func() {
			_ = client.Close()
			_ = conn.Close()
		}()

		if err := client.Hello(heloHost); err != nil {
			return classifySMTPError("MX EHLO "+mxHost, err), false
		}
		if trySTARTTLS {
			if ok, _ := client.Extension("STARTTLS"); ok {
				tlsCfg := &tls.Config{
					ServerName:         mxHost,
					MinVersion:         tls.VersionTLS12,
					InsecureSkipVerify: insecureTLS, //nolint:gosec // opportunistic fallback per RFC 7435
				}
				if err := client.StartTLS(tlsCfg); err != nil {
					return err, true
				}
			}
		}
		if err := client.Mail(envelopeFrom); err != nil {
			return classifySMTPError("MX MAIL FROM "+mxHost, err), false
		}
		for _, r := range rcpts {
			if err := client.Rcpt(r); err != nil {
				return classifySMTPError("MX RCPT TO "+r, err), false
			}
		}
		wc, err := client.Data()
		if err != nil {
			return classifySMTPError("MX DATA "+mxHost, err), false
		}
		if _, err := wc.Write(raw); err != nil {
			_ = wc.Close()
			return &DeliveryError{Permanent: false, Err: fmt.Errorf("MX write %s: %w", mxHost, err)}, false
		}
		if err := wc.Close(); err != nil {
			return classifySMTPError("MX commit "+mxHost, err), false
		}
		_ = client.Quit()
		return nil, false
	}

	err, tlsFailed := attempt(true, false)
	if tlsFailed {
		// Opportunistic MTA-to-MTA retry when remote MX presents self-signed/mismatched cert (RFC 7435)
		err, _ = attempt(true, true)
	}
	return err
}

func dialSMTP(ctx context.Context, host, addr, enc string) (*smtp.Client, net.Conn, error) {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsCfg := &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	}

	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "tls", "smtps":
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err := tlsDialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, nil, fmt.Errorf("smtp tls dial: %w", err)
		}
		client, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("smtp client init: %w", err)
		}
		return client, conn, nil

	case "none", "plain":
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, nil, fmt.Errorf("smtp dial: %w", err)
		}
		client, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("smtp client init: %w", err)
		}
		return client, conn, nil

	default: // "starttls"
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, nil, fmt.Errorf("smtp dial: %w", err)
		}
		client, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("smtp client init: %w", err)
		}
		if ok, _ := client.Extension("STARTTLS"); !ok {
			_ = client.Close()
			_ = conn.Close()
			return nil, nil, errors.New("smtp server does not advertise STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			_ = conn.Close()
			return nil, nil, fmt.Errorf("smtp STARTTLS: %w", err)
		}
		return client, conn, nil
	}
}

// BuildMIME formats an RFC 5322 MIME email message and returns its raw bytes and Message-ID.
func BuildMIME(msg Message) ([]byte, string, error) {
	domainPart := "veyldock.local"
	if _, dom, ok := strings.Cut(msg.FromAddr, "@"); ok && dom != "" {
		domainPart = sanitizeHeader(dom)
	}
	msgID := fmt.Sprintf("<%s@%s>", uuid.NewString(), domainPart)

	fromHeader := (&mail.Address{
		Name:    sanitizeHeader(msg.FromName),
		Address: msg.FromAddr,
	}).String()

	var buf bytes.Buffer
	writeHeader := func(k, v string) {
		if v == "" {
			return
		}
		buf.WriteString(sanitizeHeader(k))
		buf.WriteString(": ")
		buf.WriteString(sanitizeHeader(v))
		buf.WriteString("\r\n")
	}

	writeHeader("Date", time.Now().UTC().Format(time.RFC1123Z))
	writeHeader("Message-ID", msgID)
	writeHeader("MIME-Version", "1.0")
	writeHeader("From", fromHeader)
	if msg.ReplyTo != "" {
		writeHeader("Reply-To", sanitizeHeader(msg.ReplyTo))
	}
	writeHeader("To", msg.To)
	if len(msg.CC) > 0 {
		ccCleaned := make([]string, 0, len(msg.CC))
		for _, c := range msg.CC {
			if s := sanitizeHeader(c); s != "" {
				ccCleaned = append(ccCleaned, s)
			}
		}
		if len(ccCleaned) > 0 {
			writeHeader("Cc", strings.Join(ccCleaned, ", "))
		}
	}
	writeHeader("Subject", mime.QEncoding.Encode("utf-8", sanitizeHeader(msg.Subject)))
	if msg.InReplyTo != "" {
		writeHeader("In-Reply-To", sanitizeHeader(msg.InReplyTo))
	}
	if msg.References != "" {
		writeHeader("References", sanitizeHeader(msg.References))
	}
	for k, v := range msg.ExtraHeaders {
		writeHeader(k, v)
	}

	bodyText := normalizeCRLF(msg.TextBody)
	bodyHTML := normalizeCRLF(msg.HTMLBody)

	if len(msg.Attachments) > 0 {
		mixedBoundary := "mix_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		writeHeader("Content-Type", fmt.Sprintf(`multipart/mixed; boundary="%s"`, mixedBoundary))
		buf.WriteString("\r\n")

		buf.WriteString("--" + mixedBoundary + "\r\n")
		writeBodyPart(&buf, bodyText, bodyHTML)

		for _, att := range msg.Attachments {
			if att == nil {
				continue
			}
			fname := sanitizeHeader(filepath.Base(strings.TrimSpace(att.Filename)))
			if fname == "" || fname == "." {
				fname = "attachment"
			}
			ct := sanitizeHeader(att.ContentType)
			if ct == "" {
				ct = "application/octet-stream"
			}
			buf.WriteString("\r\n--" + mixedBoundary + "\r\n")
			buf.WriteString(fmt.Sprintf("Content-Type: %s; name=%q\r\n", ct, fname))
			buf.WriteString("Content-Transfer-Encoding: base64\r\n")
			buf.WriteString(fmt.Sprintf("Content-Disposition: attachment; filename=%q\r\n\r\n", fname))
			writeBase64Lines(&buf, att.Data)
		}
		buf.WriteString("\r\n--" + mixedBoundary + "--\r\n")
	} else {
		writeBodyHeaderAndContent(&buf, bodyText, bodyHTML)
	}

	return buf.Bytes(), msgID, nil
}

func writeBodyHeaderAndContent(buf *bytes.Buffer, textBody, htmlBody string) {
	if textBody != "" && htmlBody != "" {
		alt := "alt_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		buf.WriteString(fmt.Sprintf("Content-Type: multipart/alternative; boundary=\"%s\"\r\n\r\n", alt))
		buf.WriteString("--" + alt + "\r\n")
		writeSinglePart(buf, "text/plain; charset=UTF-8", textBody)
		buf.WriteString("\r\n--" + alt + "\r\n")
		writeSinglePart(buf, "text/html; charset=UTF-8", htmlBody)
		buf.WriteString("\r\n--" + alt + "--\r\n")
		return
	}
	if htmlBody != "" {
		writeSinglePart(buf, "text/html; charset=UTF-8", htmlBody)
		return
	}
	writeSinglePart(buf, "text/plain; charset=UTF-8", textBody)
}

func writeBodyPart(buf *bytes.Buffer, textBody, htmlBody string) {
	writeBodyHeaderAndContent(buf, textBody, htmlBody)
}

func writeSinglePart(buf *bytes.Buffer, contentType, body string) {
	buf.WriteString("Content-Type: " + contentType + "\r\n")
	buf.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	writeBase64Lines(buf, []byte(body))
}

func writeBase64Lines(buf *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for i := 0; i < len(enc); i += 76 {
		end := i + 76
		if end > len(enc) {
			end = len(enc)
		}
		buf.WriteString(enc[i:end])
		buf.WriteString("\r\n")
	}
	if len(enc) == 0 {
		buf.WriteString("\r\n")
	}
}

func parseEmailAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty email address")
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(addr.Address), nil
}

func parseEmailAddrList(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty email address")
	}
	list, err := mail.ParseAddressList(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		addr := strings.TrimSpace(a.Address)
		if addr != "" {
			out = append(out, addr)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("empty email address")
	}
	return out, nil
}

func parseEmailAddrListSlice(items []string) ([]string, error) {
	var out []string
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		parsed, err := parseEmailAddrList(item)
		if err != nil {
			return nil, err
		}
		out = append(out, parsed...)
	}
	return out, nil
}

func uniqueEmailAddrs(groups ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, g := range groups {
		for _, raw := range g {
			key := strings.ToLower(strings.TrimSpace(raw))
			if key == "" {
				continue
			}
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				out = append(out, strings.TrimSpace(raw))
			}
		}
	}
	return out
}

func sanitizeHeader(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}

func normalizeCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// NormalizePort resolves a sensible default SMTP port for the given encryption mode.
func NormalizePort(port int, enc string) int {
	if port > 0 && port <= 65535 {
		return port
	}
	if strings.EqualFold(strings.TrimSpace(enc), "tls") {
		return 465
	}
	return 587
}

// NormalizeEncryption clamps SMTP transport security to starttls, tls, or none.
func NormalizeEncryption(enc string) string {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "tls", "smtps":
		return "tls"
	case "none", "plain":
		return "none"
	default:
		return "starttls"
	}
}

// NormalizeDeliveryMode clamps outbound delivery mode to "relay" or "direct_mx".
func NormalizeDeliveryMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "direct_mx", "direct", "mx":
		return domain.DeliveryModeDirectMX
	default:
		return domain.DeliveryModeRelay
	}
}
