package mailbridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/smtp"
)

// SubmissionServer serves authenticated ESMTP Submission (:587 STARTTLS or :465 implicit TLS)
// for external mail clients (Thunderbird, Apple Mail, K-9 / FairEmail) backed by per-user App Passwords.
type SubmissionServer struct {
	addr        string
	backend     *Backend
	outbound    *outbound.Service
	domains     *service.DomainService
	implicitTLS bool
	maxSize     int64

	mu     sync.Mutex
	ln     net.Listener
	closed bool
	conns  map[net.Conn]struct{}
	wg     sync.WaitGroup
}

// NewSubmissionServer constructs an authenticated SMTP Submission listener.
func NewSubmissionServer(
	addr string,
	b *Backend,
	outSvc *outbound.Service,
	domains *service.DomainService,
	maxSize int64,
	implicitTLS bool,
) *SubmissionServer {
	if maxSize <= 0 {
		maxSize = 25 * 1024 * 1024
	}
	return &SubmissionServer{
		addr:        addr,
		backend:     b,
		outbound:    outSvc,
		domains:     domains,
		implicitTLS: implicitTLS,
		maxSize:     maxSize,
		conns:       make(map[net.Conn]struct{}),
	}
}

// ListenAndServe accepts Submission connections until Close is invoked.
func (s *SubmissionServer) ListenAndServe() error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	s.ln = ln
	s.mu.Unlock()

	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			return err
		}
		s.trackConn(conn, true)
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer s.trackConn(c, false)
			defer func() { _ = c.Close() }()
			s.serveConn(c)
		}(conn)
	}
}

// Close shuts down the Submission listener and active client connections.
func (s *SubmissionServer) Close() error {
	s.mu.Lock()
	s.closed = true
	ln := s.ln
	s.ln = nil
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	s.wg.Wait()
	return err
}

func (s *SubmissionServer) trackConn(c net.Conn, add bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if add {
		s.conns[c] = struct{}{}
	} else {
		delete(s.conns, c)
	}
}

type submissionSession struct {
	server  *SubmissionServer
	conn    net.Conn
	rw      *bufio.ReadWriter
	writeMu sync.Mutex
	isTLS   bool
	helo    string
	user    *domain.User
	mailbox *domain.Mailbox
	from    string
	rcpts   []string
}

func (s *SubmissionServer) serveConn(conn net.Conn) {
	isTLS := false
	if s.implicitTLS {
		if s.backend == nil || s.backend.TLSConfig == nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		tconn := tls.Server(conn, s.backend.TLSConfig)
		if err := tconn.Handshake(); err != nil {
			return
		}
		_ = tconn.SetDeadline(time.Time{})
		conn = tconn
		isTLS = true
	}

	sess := &submissionSession{
		server: s,
		conn:   conn,
		rw:     bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn)),
		isTLS:  isTLS,
	}

	dom := "veyldock.local"
	if s.domains != nil {
		dom = s.domains.DefaultDomain()
	} else if s.backend != nil && s.backend.Domain != "" {
		dom = s.backend.Domain
	}

	_ = sess.writeLine(fmt.Sprintf("220 %s ESMTP VeylDock Submission ready", dom))

	for {
		_ = sess.conn.SetReadDeadline(time.Now().Add(10 * time.Minute))
		line, err := sess.readLine()
		if err != nil {
			return
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		cmd, args := splitCommandAndArgs(trimmed)
		switch cmd {
		case "EHLO":
			if args == "" {
				_ = sess.writeLine("501 Syntax: EHLO hostname")
				continue
			}
			sess.helo = args
			_ = sess.writeLine(fmt.Sprintf("250-%s Hello %s", dom, args))
			_ = sess.writeLine("250-PIPELINING")
			_ = sess.writeLine("250-8BITMIME")
			_ = sess.writeLine("250-SMTPUTF8")
			_ = sess.writeLine(fmt.Sprintf("250-SIZE %d", s.maxSize))
			if !sess.isTLS && s.backend != nil && s.backend.TLSConfig != nil {
				_ = sess.writeLine("250-STARTTLS")
				// Still advertise AUTH only after STARTTLS unless client allows insecure fallback
				_ = sess.writeLine("250 AUTH PLAIN LOGIN")
			} else {
				_ = sess.writeLine("250 AUTH PLAIN LOGIN")
			}

		case "HELO":
			if args == "" {
				_ = sess.writeLine("501 Syntax: HELO hostname")
				continue
			}
			sess.helo = args
			_ = sess.writeLine(fmt.Sprintf("250 %s Hello %s", dom, args))

		case "STARTTLS":
			if sess.isTLS || s.backend == nil || s.backend.TLSConfig == nil {
				_ = sess.writeLine("454 4.7.0 TLS unavailable")
				continue
			}
			_ = sess.writeLine("220 2.0.0 Ready to start TLS")
			tconn := tls.Server(sess.conn, s.backend.TLSConfig)
			if err := tconn.Handshake(); err != nil {
				return
			}
			sess.conn = tconn
			sess.rw = bufio.NewReadWriter(bufio.NewReader(tconn), bufio.NewWriter(tconn))
			sess.isTLS = true
			sess.helo = ""
			sess.resetEnvelope()

		case "AUTH":
			if sess.user != nil {
				_ = sess.writeLine("503 5.5.1 Already authenticated")
				continue
			}
			if s.backend != nil && s.backend.TLSConfig != nil && !sess.isTLS {
				_ = sess.writeLine("538 5.7.11 Encryption required for authentication (use STARTTLS)")
				continue
			}
			sess.handleAuth(args)

		case "MAIL":
			if sess.user == nil {
				_ = sess.writeLine("530 5.7.0 Authentication required")
				continue
			}
			sess.handleMailFrom(args)

		case "RCPT":
			if sess.user == nil {
				_ = sess.writeLine("530 5.7.0 Authentication required")
				continue
			}
			if sess.from == "" {
				_ = sess.writeLine("503 5.5.1 Need MAIL FROM command first")
				continue
			}
			sess.handleRcptTo(args)

		case "DATA":
			if sess.user == nil {
				_ = sess.writeLine("530 5.7.0 Authentication required")
				continue
			}
			if sess.from == "" || len(sess.rcpts) == 0 {
				_ = sess.writeLine("503 5.5.1 Need MAIL FROM and RCPT TO before DATA")
				continue
			}
			sess.handleData()

		case "RSET":
			sess.resetEnvelope()
			_ = sess.writeLine("250 2.0.0 Reset ok")

		case "NOOP":
			_ = sess.writeLine("250 2.0.0 Ok")

		case "QUIT":
			_ = sess.writeLine("221 2.0.0 Bye")
			return

		default:
			_ = sess.writeLine("502 5.5.2 Command not implemented")
		}
	}
}

func (sess *submissionSession) resetEnvelope() {
	sess.from = ""
	sess.mailbox = nil
	sess.rcpts = nil
}

func (sess *submissionSession) handleAuth(args string) {
	mech, initial := splitCommandAndArgs(args)
	switch mech {
	case "PLAIN":
		tokenB64 := strings.TrimSpace(initial)
		if tokenB64 == "" {
			_ = sess.writeLine("334 ")
			resp, err := sess.readLine()
			if err != nil {
				return
			}
			tokenB64 = strings.TrimSpace(resp)
		}
		if tokenB64 == "*" {
			_ = sess.writeLine("501 5.7.0 Authentication cancelled")
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(tokenB64)
		if err != nil {
			_ = sess.writeLine("501 5.5.4 Invalid base64 credentials")
			return
		}
		parts := bytes.Split(decoded, []byte{0})
		if len(parts) != 3 {
			_ = sess.writeLine("501 5.5.4 Malformed PLAIN payload")
			return
		}
		sess.verifyAndSetUser(string(parts[1]), string(parts[2]))

	case "LOGIN":
		userB64 := strings.TrimSpace(initial)
		if userB64 == "" {
			_ = sess.writeLine("334 VXNlcm5hbWU6")
			resp, err := sess.readLine()
			if err != nil {
				return
			}
			userB64 = strings.TrimSpace(resp)
		}
		if userB64 == "*" {
			_ = sess.writeLine("501 5.7.0 Authentication cancelled")
			return
		}
		userBytes, err := base64.StdEncoding.DecodeString(userB64)
		if err != nil {
			_ = sess.writeLine("501 5.5.4 Invalid base64 username")
			return
		}
		_ = sess.writeLine("334 UGFzc3dvcmQ6")
		passLine, err := sess.readLine()
		if err != nil {
			return
		}
		passLine = strings.TrimSpace(passLine)
		if passLine == "*" {
			_ = sess.writeLine("501 5.7.0 Authentication cancelled")
			return
		}
		passBytes, err := base64.StdEncoding.DecodeString(passLine)
		if err != nil {
			_ = sess.writeLine("501 5.5.4 Invalid base64 password")
			return
		}
		sess.verifyAndSetUser(string(userBytes), string(passBytes))

	default:
		_ = sess.writeLine("504 5.5.4 Unrecognized authentication mechanism")
	}
}

func (sess *submissionSession) verifyAndSetUser(login, appPassword string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	user, err := sess.server.backend.Authenticate(ctx, login, appPassword)
	if err != nil || user == nil {
		_ = sess.writeLine("535 5.7.8 Authentication credentials invalid (use your VeylDock App Password)")
		return
	}
	sess.user = user
	_ = sess.writeLine("235 2.7.0 Authentication successful")
}

func (sess *submissionSession) handleMailFrom(args string) {
	addr, ok := parseSMTPPathArg(args, "FROM:")
	if !ok {
		_ = sess.writeLine("501 5.5.4 Syntax: MAIL FROM:<address>")
		return
	}
	addr = strings.ToLower(strings.TrimSpace(addr))
	if sess.server.backend == nil || sess.server.backend.Mailboxes == nil {
		_ = sess.writeLine("451 4.3.0 Mailbox lookup unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	mb, err := sess.server.backend.Mailboxes.FindByAddress(ctx, addr)
	cancel()
	if err != nil {
		_ = sess.writeLine("451 4.3.0 Database lookup failed")
		return
	}
	if mb == nil || mb.IsExpired() {
		_ = sess.writeLine("550 5.7.1 Sender alias not found or expired in VeylDock")
		return
	}
	allowed := mb.UserID == sess.user.ID || (sess.user.Role == domain.RoleAdmin && mb.UserID == "")
	if !allowed {
		if role, rErr := sess.server.backend.Mailboxes.GetMemberRole(ctx, mb.ID, sess.user.ID); rErr == nil && role == "editor" {
			allowed = true
		}
	}
	if !allowed {
		_ = sess.writeLine("550 5.7.1 Not authorized to send from this alias")
		return
	}

	sess.from = addr
	sess.mailbox = mb
	sess.rcpts = nil
	_ = sess.writeLine("250 2.1.0 Originator ok")
}

func (sess *submissionSession) handleRcptTo(args string) {
	addr, ok := parseSMTPPathArg(args, "TO:")
	if !ok {
		_ = sess.writeLine("501 5.5.4 Syntax: RCPT TO:<address>")
		return
	}
	if len(sess.rcpts) >= 100 {
		_ = sess.writeLine("452 4.5.3 Too many recipients")
		return
	}
	parsed, err := mail.ParseAddress(addr)
	if err != nil || !strings.Contains(parsed.Address, "@") {
		_ = sess.writeLine("501 5.1.3 Invalid recipient address")
		return
	}
	sess.rcpts = append(sess.rcpts, strings.TrimSpace(parsed.Address))
	_ = sess.writeLine("250 2.1.5 Recipient ok")
}

func (sess *submissionSession) handleData() {
	if sess.server.outbound == nil {
		_ = sess.writeLine("451 4.3.0 Outbound delivery subsystem unavailable")
		return
	}
	_ = sess.writeLine("354 End data with <CR><LF>.<CR><LF>")

	rawBytes, tooLarge, err := sess.readDotTerminatedData(sess.server.maxSize)
	if err != nil {
		_ = sess.writeLine("451 4.4.2 Read failure during DATA")
		return
	}
	if tooLarge {
		_ = sess.writeLine("552 5.3.4 Message size exceeds maximum allowed limit")
		sess.resetEnvelope()
		return
	}

	parsed, pErr := smtp.Parse(bytes.NewReader(rawBytes), smtp.ParseOptions{})
	if pErr != nil {
		_ = sess.writeLine("550 5.6.0 Failed to parse MIME message")
		sess.resetEnvelope()
		return
	}

	atts := make([]*domain.AttachmentInput, 0, len(parsed.Attachments))
	for _, a := range parsed.Attachments {
		if len(a.Data) == 0 {
			continue
		}
		atts = append(atts, &domain.AttachmentInput{
			Filename:    a.Filename,
			ContentType: a.ContentType,
			Data:        a.Data,
			ContentID:   a.ContentID,
			IsInline:    a.IsInline,
		})
	}

	toHeader := strings.Join(sess.rcpts, ", ")
	if th := getHeaderIgnoreCase(parsed.Headers, "To"); th != "" {
		toHeader = th
	}
	msgID := getHeaderIgnoreCase(parsed.Headers, "Message-ID")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	submittedID, err := sess.server.outbound.SubmitExternalMail(ctx, outbound.SubmissionInput{
		UserID:       sess.user.ID,
		Mailbox:      sess.mailbox,
		EnvelopeFrom: sess.from,
		Recipients:   sess.rcpts,
		MessageID:    msgID,
		Subject:      parsed.Subject,
		ToHeader:     toHeader,
		BodyText:     parsed.TextBody,
		BodyHTML:     parsed.HTMLBody,
		Headers:      parsed.Headers,
		Attachments:  atts,
		RawMIME:      rawBytes,
	})
	if err != nil {
		slog.Warn("submission: send failed", "user", sess.user.Username, "from", sess.from, "error", err)
		_ = sess.writeLine("554 5.7.1 " + sanitizeSingleLine(err.Error()))
		sess.resetEnvelope()
		return
	}

	slog.Info("submission: accepted message",
		"user", sess.user.Username,
		"from", sess.from,
		"rcpts", len(sess.rcpts),
		"message_id", submittedID,
	)
	_ = sess.writeLine(fmt.Sprintf("250 2.0.0 Ok: queued as %s", submittedID))
	sess.resetEnvelope()
}

func (sess *submissionSession) readLine() (string, error) {
	line, err := sess.rw.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (sess *submissionSession) readDotTerminatedData(maxBytes int64) ([]byte, bool, error) {
	var buf bytes.Buffer
	exceeded := false
	for {
		line, err := sess.rw.ReadString('\n')
		if err != nil {
			return nil, false, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "." {
			break
		}
		if strings.HasPrefix(trimmed, "..") {
			trimmed = trimmed[1:]
		}
		if !exceeded {
			if int64(buf.Len()+len(trimmed)+2) > maxBytes {
				exceeded = true
				continue
			}
			buf.WriteString(trimmed)
			buf.WriteString("\r\n")
		}
	}
	return buf.Bytes(), exceeded, nil
}

func (sess *submissionSession) writeLine(line string) error {
	sess.writeMu.Lock()
	defer sess.writeMu.Unlock()
	if _, err := sess.rw.WriteString(line + "\r\n"); err != nil {
		return err
	}
	return sess.rw.Flush()
}

func splitCommandAndArgs(line string) (string, string) {
	line = strings.TrimSpace(line)
	sp := strings.IndexAny(line, " \t")
	if sp < 0 {
		return strings.ToUpper(line), ""
	}
	return strings.ToUpper(line[:sp]), strings.TrimSpace(line[sp+1:])
}

func parseSMTPPathArg(args, prefix string) (string, bool) {
	upper := strings.ToUpper(args)
	if !strings.HasPrefix(upper, prefix) {
		return "", false
	}
	rest := strings.TrimSpace(args[len(prefix):])
	// Handle both `<user@domain> SIZE=123` and `user@domain SIZE=123`
	if strings.HasPrefix(rest, "<") {
		end := strings.IndexByte(rest, '>')
		if end <= 1 {
			return "", false
		}
		return strings.TrimSpace(rest[1:end]), true
	}
	if sp := strings.IndexAny(rest, " \t"); sp > 0 {
		rest = rest[:sp]
	}
	if !strings.Contains(rest, "@") {
		return "", false
	}
	return rest, true
}

func getHeaderIgnoreCase(headers map[string]string, target string) string {
	for k, v := range headers {
		if strings.EqualFold(k, target) {
			return v
		}
	}
	return ""
}

func sanitizeSingleLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}
