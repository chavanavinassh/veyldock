package mailbridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// IMAPServer serves an optional IMAP4rev1 bridge supporting Apple Mail,
// Thunderbird, and K-9 / FairEmail using per-user application passwords.
type IMAPServer struct {
	addr    string
	backend *Backend

	mu     sync.Mutex
	ln     net.Listener
	closed bool
	conns  map[net.Conn]struct{}
	wg     sync.WaitGroup
}

// NewIMAPServer creates an IMAPServer bound to addr.
func NewIMAPServer(addr string, b *Backend) *IMAPServer {
	return &IMAPServer{
		addr:    addr,
		backend: b,
		conns:   make(map[net.Conn]struct{}),
	}
}

// ListenAndServe accepts IMAP connections until Close is invoked.
func (s *IMAPServer) ListenAndServe() error {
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

// Close stops the IMAP listener and disconnects active clients cleanly.
func (s *IMAPServer) Close() error {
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

func (s *IMAPServer) trackConn(c net.Conn, add bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if add {
		s.conns[c] = struct{}{}
	} else {
		delete(s.conns, c)
	}
}

type imapMsg struct {
	email    *domain.Email
	deleted  bool
	rendered *RenderedMessage
}

type imapSession struct {
	server    *IMAPServer
	conn      net.Conn
	rw        *bufio.ReadWriter
	writeMu   sync.Mutex
	isTLS     bool
	user      *domain.User
	selected  string
	readOnly  bool
	msgs      []*imapMsg
	rendered  map[string]*RenderedMessage
}

func (s *IMAPServer) serveConn(conn net.Conn) {
	sess := &imapSession{
		server:   s,
		conn:     conn,
		rw:       bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn)),
		rendered: make(map[string]*RenderedMessage),
	}

	_ = sess.writeLine(fmt.Sprintf("* OK [CAPABILITY %s] VeylDock IMAP4rev1 ready", sess.capabilityString()))

	for {
		_ = sess.conn.SetReadDeadline(time.Now().Add(15 * time.Minute))
		line, err := sess.readCommandLine()
		if err != nil {
			return
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		tag, rest := nextToken(trimmed)
		if tag == "" || rest == "" {
			if tag != "" {
				_ = sess.writeLine(tag + " BAD Missing command")
			}
			continue
		}
		cmd, argsRaw := nextToken(rest)
		cmd = strings.ToUpper(cmd)

		switch cmd {
		case "CAPABILITY":
			_ = sess.writeLine("* CAPABILITY " + sess.capabilityString())
			_ = sess.writeLine(tag + " OK CAPABILITY completed")

		case "NOOP":
			sess.syncSelectedUpdates()
			_ = sess.writeLine(tag + " OK NOOP completed")

		case "LOGOUT":
			_ = sess.writeLine("* BYE VeylDock IMAP4rev1 server logging out")
			_ = sess.writeLine(tag + " OK LOGOUT completed")
			return

		case "ID":
			_ = sess.writeLine(`* ID ("name" "VeylDock" "version" "1.0")`)
			_ = sess.writeLine(tag + " OK ID completed")

		case "STARTTLS":
			if sess.isTLS || s.backend.TLSConfig == nil {
				_ = sess.writeLine(tag + " BAD TLS unavailable")
				continue
			}
			_ = sess.writeLine(tag + " OK Begin TLS negotiation now")
			tlsConn := tls.Server(sess.conn, s.backend.TLSConfig)
			if err := tlsConn.Handshake(); err != nil {
				slog.Warn("imap: TLS handshake failed", "error", err)
				return
			}
			sess.conn = tlsConn
			sess.rw = bufio.NewReadWriter(bufio.NewReader(tlsConn), bufio.NewWriter(tlsConn))
			sess.isTLS = true

		case "LOGIN":
			tokens, ok := parseArgTokens(argsRaw)
			if !ok || len(tokens) < 2 {
				_ = sess.writeLine(tag + " BAD LOGIN requires user and password")
				continue
			}
			u, err := s.backend.Authenticate(context.Background(), tokens[0], tokens[1])
			if err != nil {
				_ = sess.writeLine(tag + " NO [AUTHENTICATIONFAILED] Invalid credentials")
				continue
			}
			sess.user = u
			_ = sess.writeLine(fmt.Sprintf("%s OK [CAPABILITY %s] Logged in", tag, sess.capabilityString()))

		case "AUTHENTICATE":
			mech, initialB64 := nextToken(argsRaw)
			if !strings.EqualFold(mech, "PLAIN") {
				_ = sess.writeLine(tag + " NO Unsupported authentication mechanism")
				continue
			}
			payloadB64 := strings.TrimSpace(initialB64)
			if payloadB64 == "" {
				_ = sess.writeLine("+ ")
				respLine, err := sess.rw.ReadString('\n')
				if err != nil {
					return
				}
				payloadB64 = strings.TrimRight(respLine, "\r\n")
			}
			if payloadB64 == "*" {
				_ = sess.writeLine(tag + " BAD Authentication cancelled")
				continue
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.Trim(payloadB64, `"`))
			if err != nil {
				_ = sess.writeLine(tag + " BAD Invalid base64 SASL payload")
				continue
			}
			parts := bytes.Split(decoded, []byte{0})
			if len(parts) < 3 {
				_ = sess.writeLine(tag + " BAD Malformed SASL PLAIN payload")
				continue
			}
			u, err := s.backend.Authenticate(context.Background(), string(parts[1]), string(parts[2]))
			if err != nil {
				_ = sess.writeLine(tag + " NO [AUTHENTICATIONFAILED] Invalid credentials")
				continue
			}
			sess.user = u
			_ = sess.writeLine(fmt.Sprintf("%s OK [CAPABILITY %s] Authenticated", tag, sess.capabilityString()))

		default:
			if sess.user == nil {
				_ = sess.writeLine(tag + " NO Authenticate first")
				continue
			}
			if !sess.handleAuthedCommand(tag, cmd, argsRaw) {
				return
			}
		}
	}
}

func (sess *imapSession) capabilityString() string {
	caps := []string{"IMAP4rev1", "AUTH=PLAIN", "SASL-IR", "ID", "NAMESPACE", "SPECIAL-USE", "MOVE", "UIDPLUS", "IDLE", "LITERAL+"}
	if !sess.isTLS && sess.server.backend.TLSConfig != nil {
		caps = append(caps, "STARTTLS")
	}
	return strings.Join(caps, " ")
}

func (sess *imapSession) writeLine(line string) error {
	sess.writeMu.Lock()
	defer sess.writeMu.Unlock()
	if _, err := sess.rw.WriteString(line + "\r\n"); err != nil {
		return err
	}
	return sess.rw.Flush()
}

func (sess *imapSession) writeRaw(b []byte) error {
	sess.writeMu.Lock()
	defer sess.writeMu.Unlock()
	if _, err := sess.rw.Write(b); err != nil {
		return err
	}
	return sess.rw.Flush()
}

// readCommandLine reads one IMAP command line including any {N} or {N+} literal payloads.
func (sess *imapSession) readCommandLine() (string, error) {
	var full strings.Builder
	for {
		chunk, err := sess.rw.ReadString('\n')
		if err != nil {
			return "", err
		}
		trimmed := strings.TrimRight(chunk, "\r\n")
		litLen, plus, hasLit := trailingLiteralLen(trimmed)
		if !hasLit {
			full.WriteString(trimmed)
			return full.String(), nil
		}

		// Replace {N}/{N+} with an encoded placeholder or quoted content? Read exact literal bytes and encode safely!
		withoutBrace := strings.TrimSuffix(trimmed, fmt.Sprintf("{%d+}", litLen))
		if !plus {
			withoutBrace = strings.TrimSuffix(trimmed, fmt.Sprintf("{%d}", litLen))
			if err := sess.writeLine("+ Ready for literal data"); err != nil {
				return "", err
			}
		}
		if litLen < 0 || litLen > 2*1024*1024 {
			return "", fmt.Errorf("literal too large")
		}
		buf := make([]byte, litLen)
		if _, err := io.ReadFull(sess.rw, buf); err != nil {
			return "", err
		}
		full.WriteString(withoutBrace)
		full.WriteByte('"')
		esc := strings.ReplaceAll(string(buf), `\`, `\\`)
		esc = strings.ReplaceAll(esc, `"`, `\"`)
		esc = strings.ReplaceAll(esc, "\r", " ")
		esc = strings.ReplaceAll(esc, "\n", " ")
		full.WriteString(esc)
		full.WriteByte('"')
	}
}

func trailingLiteralLen(line string) (int, bool, bool) {
	if !strings.HasSuffix(line, "}") {
		return 0, false, false
	}
	open := strings.LastIndexByte(line, '{')
	if open < 0 {
		return 0, false, false
	}
	inner := line[open+1 : len(line)-1]
	plus := strings.HasSuffix(inner, "+")
	if plus {
		inner = strings.TrimSuffix(inner, "+")
	}
	n, err := strconv.Atoi(inner)
	if err != nil {
		return 0, false, false
	}
	return n, plus, true
}

func (sess *imapSession) handleAuthedCommand(tag, cmd, argsRaw string) bool {
	switch cmd {
	case "NAMESPACE":
		_ = sess.writeLine(`* NAMESPACE (("" "/")) NIL NIL`)
		_ = sess.writeLine(tag + " OK NAMESPACE completed")

	case "LIST", "LSUB":
		tokens, _ := parseArgTokens(argsRaw)
		pattern := "*"
		if len(tokens) >= 2 {
			pattern = tokens[1]
		}
		if pattern == "" {
			_ = sess.writeLine(fmt.Sprintf(`* %s (\Noselect) "/" ""`, cmd))
			_ = sess.writeLine(fmt.Sprintf("%s OK %s completed", tag, cmd))
			return true
		}
		folders := []struct {
			name  string
			attrs string
		}{
			{"INBOX", `\HasNoChildren`},
			{"Sent", `\HasNoChildren \Sent`},
			{"Archive", `\HasNoChildren \Archive`},
			{"Starred", `\HasNoChildren \Flagged`},
			{"Trash", `\HasNoChildren \Trash`},
		}
		for _, f := range folders {
			if matchIMAPPattern(f.name, pattern) {
				_ = sess.writeLine(fmt.Sprintf(`* %s (%s) "/" "%s"`, cmd, f.attrs, f.name))
			}
		}
		_ = sess.writeLine(fmt.Sprintf("%s OK %s completed", tag, cmd))

	case "STATUS":
		tokens, ok := parseArgTokens(argsRaw)
		if !ok || len(tokens) < 2 {
			_ = sess.writeLine(tag + " BAD Invalid STATUS arguments")
			return true
		}
		canon, okF := CanonicalFolder(tokens[0])
		if !okF {
			_ = sess.writeLine(tag + " NO Mailbox does not exist")
			return true
		}
		loaded, err := sess.server.backend.LoadFolderEmails(context.Background(), sess.user.ID, canon)
		if err != nil {
			_ = sess.writeLine(tag + " NO Failed to query mailbox")
			return true
		}
		reqItems := parseStatusItems(tokens[1])
		var maxUID uint32
		unseen := 0
		for _, e := range loaded {
			uid := messageUID(e)
			if uid > maxUID {
				maxUID = uid
			}
			if !e.IsRead {
				unseen++
			}
		}
		var parts []string
		for _, item := range reqItems {
			switch item {
			case "MESSAGES":
				parts = append(parts, fmt.Sprintf("MESSAGES %d", len(loaded)))
			case "RECENT":
				parts = append(parts, "RECENT 0")
			case "UIDNEXT":
				parts = append(parts, fmt.Sprintf("UIDNEXT %d", maxUID+1))
			case "UIDVALIDITY":
				parts = append(parts, "UIDVALIDITY 1")
			case "UNSEEN":
				parts = append(parts, fmt.Sprintf("UNSEEN %d", unseen))
			}
		}
		_ = sess.writeLine(fmt.Sprintf(`* STATUS "%s" (%s)`, canon, strings.Join(parts, " ")))
		_ = sess.writeLine(tag + " OK STATUS completed")

	case "SELECT", "EXAMINE":
		tokens, ok := parseArgTokens(argsRaw)
		if !ok || len(tokens) < 1 {
			_ = sess.writeLine(tag + " BAD Mailbox name required")
			return true
		}
		canon, okF := CanonicalFolder(tokens[0])
		if !okF {
			_ = sess.writeLine(tag + " NO [TRYCREATE] Mailbox does not exist")
			return true
		}
		loaded, err := sess.server.backend.LoadFolderEmails(context.Background(), sess.user.ID, canon)
		if err != nil {
			_ = sess.writeLine(tag + " NO Failed to open mailbox")
			return true
		}
		sess.selected = canon
		sess.readOnly = cmd == "EXAMINE"
		sess.msgs = make([]*imapMsg, len(loaded))
		var maxUID uint32
		firstUnseen := 0
		for i, e := range loaded {
			sess.msgs[i] = &imapMsg{email: e}
			if uid := messageUID(e); uid > maxUID {
				maxUID = uid
			}
			if !e.IsRead && firstUnseen == 0 {
				firstUnseen = i + 1
			}
		}
		_ = sess.writeLine(`* FLAGS (\Seen \Flagged \Deleted)`)
		_ = sess.writeLine(`* OK [PERMANENTFLAGS (\Seen \Flagged \Deleted \*)] Flags permitted`)
		_ = sess.writeLine(fmt.Sprintf("* %d EXISTS", len(sess.msgs)))
		_ = sess.writeLine("* 0 RECENT")
		_ = sess.writeLine("* OK [UIDVALIDITY 1] UIDs valid")
		_ = sess.writeLine(fmt.Sprintf("* OK [UIDNEXT %d] Predicted next UID", maxUID+1))
		if firstUnseen > 0 {
			_ = sess.writeLine(fmt.Sprintf("* OK [UNSEEN %d] First unseen message", firstUnseen))
		}
		if sess.readOnly {
			_ = sess.writeLine(fmt.Sprintf("%s OK [READ-ONLY] EXAMINE completed", tag))
		} else {
			_ = sess.writeLine(fmt.Sprintf("%s OK [READ-WRITE] SELECT completed", tag))
		}

	case "CHECK":
		_ = sess.writeLine(tag + " OK CHECK completed")

	case "UNSELECT":
		sess.selected = ""
		sess.msgs = nil
		_ = sess.writeLine(tag + " OK UNSELECT completed")

	case "CLOSE":
		if sess.selected != "" {
			if !sess.readOnly {
				sess.applyExpunge(false)
			}
			sess.selected = ""
			sess.msgs = nil
		}
		_ = sess.writeLine(tag + " OK CLOSE completed")

	case "EXPUNGE":
		if sess.selected == "" {
			_ = sess.writeLine(tag + " BAD Select a mailbox first")
			return true
		}
		if sess.readOnly {
			_ = sess.writeLine(tag + " NO Mailbox is read-only")
			return true
		}
		sess.applyExpunge(true)
		_ = sess.writeLine(tag + " OK EXPUNGE completed")

	case "IDLE":
		return sess.handleIdle(tag)

	case "UID":
		sub, subArgs := nextToken(argsRaw)
		sub = strings.ToUpper(sub)
		switch sub {
		case "FETCH":
			sess.handleFetch(tag, subArgs, true)
		case "SEARCH":
			sess.handleSearch(tag, subArgs, true)
		case "STORE":
			sess.handleStore(tag, subArgs, true)
		case "COPY":
			sess.handleCopyOrMove(tag, subArgs, true, false)
		case "MOVE":
			sess.handleCopyOrMove(tag, subArgs, true, true)
		default:
			_ = sess.writeLine(tag + " BAD Unsupported UID subcommand")
		}

	case "FETCH":
		sess.handleFetch(tag, argsRaw, false)
	case "SEARCH":
		sess.handleSearch(tag, argsRaw, false)
	case "STORE":
		sess.handleStore(tag, argsRaw, false)
	case "COPY":
		sess.handleCopyOrMove(tag, argsRaw, false, false)
	case "MOVE":
		sess.handleCopyOrMove(tag, argsRaw, false, true)

	default:
		_ = sess.writeLine(tag + " BAD Unknown command " + cmd)
	}
	return true
}

func (sess *imapSession) handleIdle(tag string) bool {
	if err := sess.writeLine("+ idling"); err != nil {
		return false
	}
	doneCh := make(chan string, 1)
	go func() {
		for {
			_ = sess.conn.SetReadDeadline(time.Now().Add(29 * time.Minute))
			line, err := sess.rw.ReadString('\n')
			if err != nil {
				doneCh <- ""
				return
			}
			if strings.EqualFold(strings.TrimSpace(line), "DONE") {
				doneCh <- "DONE"
				return
			}
		}
	}()

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case got := <-doneCh:
			if got == "" {
				return false
			}
			_ = sess.writeLine(tag + " OK IDLE terminated")
			return true
		case <-ticker.C:
			sess.syncSelectedUpdates()
		}
	}
}

func (sess *imapSession) syncSelectedUpdates() {
	if sess.selected == "" || sess.user == nil {
		return
	}
	loaded, err := sess.server.backend.LoadFolderEmails(context.Background(), sess.user.ID, sess.selected)
	if err != nil {
		return
	}
	existing := make(map[string]bool, len(sess.msgs))
	for _, m := range sess.msgs {
		existing[m.email.ID] = true
	}
	var added int
	for _, e := range loaded {
		if !existing[e.ID] {
			sess.msgs = append(sess.msgs, &imapMsg{email: e})
			added++
		}
	}
	if added > 0 {
		_ = sess.writeLine(fmt.Sprintf("* %d EXISTS", len(sess.msgs)))
	}
}

func (sess *imapSession) applyExpunge(emit bool) {
	kept := make([]*imapMsg, 0, len(sess.msgs))
	offset := 0
	for i, m := range sess.msgs {
		if m.deleted {
			_ = sess.server.backend.ExpungeEmail(context.Background(), m.email, sess.selected)
			if emit {
				_ = sess.writeLine(fmt.Sprintf("* %d EXPUNGE", i+1-offset))
			}
			offset++
			continue
		}
		kept = append(kept, m)
	}
	sess.msgs = kept
}

func (sess *imapSession) getRendered(e *domain.Email) *RenderedMessage {
	if r, ok := sess.rendered[e.ID]; ok {
		return r
	}
	r := RenderMessage(context.Background(), sess.server.backend.Emails, e)
	sess.rendered[e.ID] = &r
	return &r
}

func (sess *imapSession) selectIndices(setStr string, byUID bool) []int {
	if len(sess.msgs) == 0 {
		return nil
	}
	ranges := parseIMAPSeqSet(setStr, byUID, sess.msgs)
	var out []int
	for i, m := range sess.msgs {
		val := uint32(i + 1)
		if byUID {
			val = messageUID(m.email)
		}
		if seqSetContains(ranges, val) {
			out = append(out, i)
		}
	}
	return out
}

func (sess *imapSession) handleFetch(tag, argsRaw string, byUID bool) {
	if sess.selected == "" {
		_ = sess.writeLine(tag + " BAD Select a mailbox first")
		return
	}
	setStr, itemStr := nextToken(argsRaw)
	if setStr == "" || itemStr == "" {
		_ = sess.writeLine(tag + " BAD Invalid FETCH syntax")
		return
	}
	items := parseFetchItems(itemStr, byUID)
	indices := sess.selectIndices(setStr, byUID)

	for _, idx := range indices {
		m := sess.msgs[idx]
		e := m.email
		uid := messageUID(e)

		var outBuf bytes.Buffer
		outBuf.WriteString(fmt.Sprintf("* %d FETCH (", idx+1))

		first := true
		appendSep := func() {
			if !first {
				outBuf.WriteByte(' ')
			}
			first = false
		}

		markSeen := false
		for _, item := range items {
			upper := strings.ToUpper(item)
			switch {
			case upper == "UID":
				appendSep()
				outBuf.WriteString(fmt.Sprintf("UID %d", uid))

			case upper == "FLAGS":
				appendSep()
				outBuf.WriteString("FLAGS (" + formatIMAPFlags(m) + ")")

			case upper == "INTERNALDATE":
				appendSep()
				outBuf.WriteString(fmt.Sprintf(`INTERNALDATE "%s"`, e.ReceivedAt.UTC().Format("02-Jan-2006 15:04:05 -0700")))

			case upper == "RFC822.SIZE":
				r := sess.getRendered(e)
				appendSep()
				outBuf.WriteString(fmt.Sprintf("RFC822.SIZE %d", len(r.Raw)))

			case upper == "ENVELOPE":
				appendSep()
				outBuf.WriteString("ENVELOPE " + FormatEnvelope(e))

			case upper == "BODYSTRUCTURE" || upper == "BODY":
				appendSep()
				r := sess.getRendered(e)
				outBuf.WriteString(upper + " " + formatSimpleBodyStructure(e, r))

			case upper == "RFC822":
				r := sess.getRendered(e)
				markSeen = true
				appendSep()
				outBuf.WriteString(fmt.Sprintf("RFC822 {%d}\r\n", len(r.Raw)))
				outBuf.Write(r.Raw)

			case upper == "RFC822.HEADER":
				r := sess.getRendered(e)
				hdr := append(append([]byte(nil), r.Headers...), "\r\n"...)
				appendSep()
				outBuf.WriteString(fmt.Sprintf("RFC822.HEADER {%d}\r\n", len(hdr)))
				outBuf.Write(hdr)

			case upper == "RFC822.TEXT":
				r := sess.getRendered(e)
				markSeen = true
				appendSep()
				outBuf.WriteString(fmt.Sprintf("RFC822.TEXT {%d}\r\n", len(r.Body)))
				outBuf.Write(r.Body)

			case strings.HasPrefix(upper, "BODY[") || strings.HasPrefix(upper, "BODY.PEEK["):
				peek := strings.HasPrefix(upper, "BODY.PEEK[")
				if !peek {
					markSeen = true
				}
				section, start, length, hasPartial := parseBodySection(item)
				payload := sess.extractBodySection(e, section)
				if hasPartial {
					if start >= len(payload) {
						payload = nil
					} else {
						end := start + length
						if end > len(payload) {
							end = len(payload)
						}
						payload = payload[start:end]
					}
				}
				appendSep()
				respTag := "BODY[" + section + "]"
				if hasPartial {
					respTag += fmt.Sprintf("<%d>", start)
				}
				outBuf.WriteString(fmt.Sprintf("%s {%d}\r\n", respTag, len(payload)))
				outBuf.Write(payload)
			}
		}

		outBuf.WriteString(")\r\n")
		if err := sess.writeRaw(outBuf.Bytes()); err != nil {
			return
		}

		if markSeen && !e.IsRead && !sess.readOnly {
			tr := true
			e.IsRead = true
			_ = sess.server.backend.UpdateFlags(context.Background(), e, domain.EmailFlagsPatch{IsRead: &tr})
		}
	}

	_ = sess.writeLine(fmt.Sprintf("%s OK %sFETCH completed", tag, map[bool]string{true: "UID "}[byUID]))
}

func (sess *imapSession) extractBodySection(e *domain.Email, section string) []byte {
	r := sess.getRendered(e)
	up := strings.ToUpper(strings.TrimSpace(section))
	switch {
	case up == "" || up == "0":
		return r.Raw
	case up == "HEADER":
		return append(append([]byte(nil), r.Headers...), "\r\n"...)
	case up == "TEXT":
		return r.Body
	case strings.HasPrefix(up, "HEADER.FIELDS.NOT"):
		fields := parseHeaderFieldList(section[len("HEADER.FIELDS.NOT"):])
		return ExtractHeaderFields(r.Headers, fields, false)
	case strings.HasPrefix(up, "HEADER.FIELDS"):
		fields := parseHeaderFieldList(section[len("HEADER.FIELDS"):])
		return ExtractHeaderFields(r.Headers, fields, true)
	default:
		if part, ok := r.Parts[up]; ok {
			return part
		}
		return r.Raw
	}
}

func tokenizeSearchArgs(raw string) []string {
	tokens, _ := parseArgTokens(raw)
	var flat []string
	var pushExpanded func(tok string)
	pushExpanded = func(tok string) {
		if len(tok) >= 2 && tok[0] == '(' && tok[len(tok)-1] == ')' {
			innerTokens, _ := parseArgTokens(tok[1 : len(tok)-1])
			for _, sub := range innerTokens {
				pushExpanded(sub)
			}
			return
		}
		flat = append(flat, tok)
	}
	for _, t := range tokens {
		pushExpanded(t)
	}
	return flat
}

func (sess *imapSession) handleSearch(tag, argsRaw string, byUID bool) {
	if sess.selected == "" {
		_ = sess.writeLine(tag + " BAD Select a mailbox first")
		return
	}
	tokens := tokenizeSearchArgs(argsRaw)
	var matches []string
	for i, m := range sess.msgs {
		if matchesIMAPSearch(i+1, m, tokens) {
			if byUID {
				matches = append(matches, strconv.FormatUint(uint64(messageUID(m.email)), 10))
			} else {
				matches = append(matches, strconv.Itoa(i+1))
			}
		}
	}
	if len(matches) == 0 {
		_ = sess.writeLine("* SEARCH")
	} else {
		_ = sess.writeLine("* SEARCH " + strings.Join(matches, " "))
	}
	_ = sess.writeLine(tag + " OK SEARCH completed")
}

func (sess *imapSession) handleStore(tag, argsRaw string, byUID bool) {
	if sess.selected == "" {
		_ = sess.writeLine(tag + " BAD Select a mailbox first")
		return
	}
	if sess.readOnly {
		_ = sess.writeLine(tag + " NO Mailbox is read-only")
		return
	}
	setStr, rest := nextToken(argsRaw)
	modeRaw, flagsRaw := nextToken(rest)
	mode := strings.ToUpper(modeRaw)
	silent := strings.HasSuffix(mode, ".SILENT")
	baseMode := strings.TrimSuffix(mode, ".SILENT")
	flagTokens, _ := parseArgTokens(strings.Trim(strings.TrimSpace(flagsRaw), "()"))

	hasSeen := containsFold(flagTokens, `\Seen`)
	hasFlagged := containsFold(flagTokens, `\Flagged`)
	hasDeleted := containsFold(flagTokens, `\Deleted`)

	indices := sess.selectIndices(setStr, byUID)
	for _, idx := range indices {
		m := sess.msgs[idx]
		e := m.email
		prevRead, prevStar := e.IsRead, e.IsStarred

		switch baseMode {
		case "FLAGS":
			e.IsRead = hasSeen
			e.IsStarred = hasFlagged
			m.deleted = hasDeleted
		case "+FLAGS":
			if hasSeen {
				e.IsRead = true
			}
			if hasFlagged {
				e.IsStarred = true
			}
			if hasDeleted {
				m.deleted = true
			}
		case "-FLAGS":
			if hasSeen {
				e.IsRead = false
			}
			if hasFlagged {
				e.IsStarred = false
			}
			if hasDeleted {
				m.deleted = false
			}
		default:
			_ = sess.writeLine(tag + " BAD Invalid STORE mode")
			return
		}

		var patch domain.EmailFlagsPatch
		needDB := false
		if e.IsRead != prevRead {
			v := e.IsRead
			patch.IsRead = &v
			needDB = true
		}
		if e.IsStarred != prevStar {
			v := e.IsStarred
			patch.IsStarred = &v
			needDB = true
		}
		if needDB {
			_ = sess.server.backend.UpdateFlags(context.Background(), e, patch)
		}

		if !silent {
			_ = sess.writeLine(fmt.Sprintf("* %d FETCH (FLAGS (%s) UID %d)", idx+1, formatIMAPFlags(m), messageUID(e)))
		}
	}
	_ = sess.writeLine(tag + " OK STORE completed")
}

func (sess *imapSession) handleCopyOrMove(tag, argsRaw string, byUID, isMove bool) {
	if sess.selected == "" {
		_ = sess.writeLine(tag + " BAD Select a mailbox first")
		return
	}
	if isMove && sess.readOnly {
		_ = sess.writeLine(tag + " NO Mailbox is read-only")
		return
	}
	setStr, destRaw := nextToken(argsRaw)
	destTokens, ok := parseArgTokens(destRaw)
	if !ok || len(destTokens) == 0 {
		_ = sess.writeLine(tag + " BAD Destination mailbox required")
		return
	}
	canon, okDest := CanonicalFolder(destTokens[0])
	if !okDest {
		_ = sess.writeLine(tag + " NO [TRYCREATE] Destination mailbox does not exist")
		return
	}

	indices := sess.selectIndices(setStr, byUID)
	indexSet := make(map[int]bool, len(indices))
	var movedUIDs []string
	for _, idx := range indices {
		indexSet[idx] = true
		m := sess.msgs[idx]
		_ = sess.server.backend.MoveToFolder(context.Background(), m.email, canon)
		movedUIDs = append(movedUIDs, strconv.FormatUint(uint64(messageUID(m.email)), 10))
	}

	if len(movedUIDs) > 0 {
		uidStr := strings.Join(movedUIDs, ",")
		_ = sess.writeLine(fmt.Sprintf("* OK [COPYUID 1 %s %s]", uidStr, uidStr))
	}

	if isMove && canon != sess.selected && len(indices) > 0 {
		kept := make([]*imapMsg, 0, len(sess.msgs)-len(indices))
		removed := 0
		for i, m := range sess.msgs {
			if indexSet[i] {
				_ = sess.writeLine(fmt.Sprintf("* %d EXPUNGE", i+1-removed))
				removed++
				continue
			}
			kept = append(kept, m)
		}
		sess.msgs = kept
	}

	op := "COPY"
	if isMove {
		op = "MOVE"
	}
	_ = sess.writeLine(tag + " OK " + op + " completed")
}

func formatIMAPFlags(m *imapMsg) string {
	var flags []string
	if m.email.IsRead {
		flags = append(flags, `\Seen`)
	}
	if m.email.IsStarred {
		flags = append(flags, `\Flagged`)
	}
	if m.deleted {
		flags = append(flags, `\Deleted`)
	}
	return strings.Join(flags, " ")
}

func formatSimpleBodyStructure(e *domain.Email, r *RenderedMessage) string {
	textBytes := encodedBase64Bytes(e.BodyText)
	textLines := strings.Count(e.BodyText, "\n") + 1
	htmlBytes := encodedBase64Bytes(e.BodyHTML)
	htmlLines := strings.Count(e.BodyHTML, "\n") + 1
	hasHTML := strings.TrimSpace(e.BodyHTML) != ""
	hasText := strings.TrimSpace(e.BodyText) != ""

	var bodyStruct string
	if hasText && hasHTML {
		bodyStruct = fmt.Sprintf(
			`(("TEXT" "PLAIN" ("CHARSET" "UTF-8") NIL NIL "BASE64" %d %d)("TEXT" "HTML" ("CHARSET" "UTF-8") NIL NIL "BASE64" %d %d) "ALTERNATIVE")`,
			textBytes, textLines, htmlBytes, htmlLines,
		)
	} else if hasHTML {
		bodyStruct = fmt.Sprintf(`("TEXT" "HTML" ("CHARSET" "UTF-8") NIL NIL "BASE64" %d %d)`, htmlBytes, htmlLines)
	} else {
		if textBytes == 0 {
			textBytes = len(r.Body)
		}
		bodyStruct = fmt.Sprintf(`("TEXT" "PLAIN" ("CHARSET" "UTF-8") NIL NIL "BASE64" %d %d)`, textBytes, textLines)
	}

	if len(r.AttachmentParts) == 0 {
		return bodyStruct
	}

	var parts strings.Builder
	parts.WriteByte('(')
	parts.WriteString(bodyStruct)
	for _, ap := range r.AttachmentParts {
		ctType, ctSub, _ := strings.Cut(ap.ContentType, "/")
		if ctType == "" {
			ctType = "APPLICATION"
		}
		if ctSub == "" {
			ctSub = "OCTET-STREAM"
		}
		parts.WriteString(fmt.Sprintf(`(%s %s ("NAME" %s) NIL NIL "BASE64" %d)`,
			imapNString(strings.ToUpper(ctType)),
			imapNString(strings.ToUpper(ctSub)),
			imapNString(ap.Filename),
			ap.EncodedSize,
		))
	}
	parts.WriteString(` "MIXED")`)
	return parts.String()
}

func encodedBase64Bytes(raw string) int {
	n := len(raw)
	if n == 0 {
		return 0
	}
	encLen := ((n + 2) / 3) * 4
	lines := (encLen + 75) / 76
	return encLen + lines*2
}

func nextToken(s string) (string, string) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			return s[:i], strings.TrimLeft(s[i+1:], " \t")
		}
	}
	return s, ""
}

func parseArgTokens(s string) ([]string, bool) {
	var tokens []string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		switch s[i] {
		case '"':
			i++
			var sb strings.Builder
			closed := false
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					sb.WriteByte(s[i+1])
					i += 2
					continue
				}
				if s[i] == '"' {
					i++
					closed = true
					break
				}
				sb.WriteByte(s[i])
				i++
			}
			if !closed {
				return nil, false
			}
			tokens = append(tokens, sb.String())
		case '(':
			depth := 1
			start := i
			i++
			for i < len(s) && depth > 0 {
				if s[i] == '"' {
					i++
					for i < len(s) && s[i] != '"' {
						if s[i] == '\\' && i+1 < len(s) {
							i += 2
							continue
						}
						i++
					}
					i++
					continue
				}
				if s[i] == '(' {
					depth++
				} else if s[i] == ')' {
					depth--
				}
				i++
			}
			tokens = append(tokens, s[start:i])
		default:
			start := i
			for i < len(s) && s[i] != ' ' && s[i] != '\t' {
				i++
			}
			tokens = append(tokens, s[start:i])
		}
	}
	return tokens, true
}

func parseStatusItems(raw string) []string {
	inner := strings.Trim(strings.TrimSpace(raw), "()")
	fields := strings.Fields(inner)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		out = append(out, strings.ToUpper(f))
	}
	return out
}

func parseFetchItems(raw string, byUID bool) []string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "(") && strings.HasSuffix(raw, ")") {
		raw = raw[1 : len(raw)-1]
	}
	var items []string
	i := 0
	for i < len(raw) {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= len(raw) {
			break
		}
		start := i
		inBrackets := false
		for i < len(raw) {
			ch := raw[i]
			if ch == '[' {
				inBrackets = true
			} else if ch == ']' {
				inBrackets = false
			} else if !inBrackets && (ch == ' ' || ch == '\t') {
				break
			}
			i++
		}
		tok := raw[start:i]
		switch strings.ToUpper(tok) {
		case "ALL":
			items = append(items, "FLAGS", "INTERNALDATE", "RFC822.SIZE", "ENVELOPE")
		case "FAST":
			items = append(items, "FLAGS", "INTERNALDATE", "RFC822.SIZE")
		case "FULL":
			items = append(items, "FLAGS", "INTERNALDATE", "RFC822.SIZE", "ENVELOPE", "BODY")
		default:
			items = append(items, tok)
		}
	}
	if byUID && !containsFold(items, "UID") {
		items = append([]string{"UID"}, items...)
	}
	return items
}

func parseBodySection(tok string) (section string, start, length int, hasPartial bool) {
	open := strings.IndexByte(tok, '[')
	close := strings.IndexByte(tok, ']')
	if open >= 0 && close > open {
		section = tok[open+1 : close]
		rest := tok[close+1:]
		if strings.HasPrefix(rest, "<") && strings.HasSuffix(rest, ">") {
			inner := rest[1 : len(rest)-1]
			if sStr, lStr, ok := strings.Cut(inner, "."); ok {
				if sv, err1 := strconv.Atoi(sStr); err1 == nil {
					if lv, err2 := strconv.Atoi(lStr); err2 == nil && sv >= 0 && lv >= 0 {
						start, length, hasPartial = sv, lv, true
					}
				}
			}
		}
	}
	return section, start, length, hasPartial
}

func parseHeaderFieldList(raw string) []string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "(")
	raw = strings.TrimSuffix(raw, ")")
	return strings.Fields(raw)
}

type uidRange struct{ min, max uint32 }

func parseIMAPSeqSet(spec string, byUID bool, msgs []*imapMsg) []uidRange {
	var maxVal uint32
	if byUID {
		for _, m := range msgs {
			if u := messageUID(m.email); u > maxVal {
				maxVal = u
			}
		}
		if maxVal == 0 {
			maxVal = 1
		}
	} else {
		maxVal = uint32(len(msgs))
	}

	var out []uidRange
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		aStr, bStr, hasColon := strings.Cut(part, ":")
		a := parseSeqBound(aStr, maxVal)
		b := a
		if hasColon {
			if byUID && strings.TrimSpace(bStr) == "*" && a > maxVal {
				// RFC sync queries like "UID FETCH <next>:*" when nothing >= next exists must stay empty.
				continue
			}
			b = parseSeqBound(bStr, maxVal)
		}
		if a > b {
			a, b = b, a
		}
		out = append(out, uidRange{min: a, max: b})
	}
	return out
}

func parseSeqBound(raw string, maxVal uint32) uint32 {
	if strings.TrimSpace(raw) == "*" {
		return maxVal
	}
	n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func seqSetContains(ranges []uidRange, val uint32) bool {
	for _, r := range ranges {
		if val >= r.min && val <= r.max {
			return true
		}
	}
	return false
}

func matchIMAPPattern(mailbox, pattern string) bool {
	if pattern == "*" || pattern == "%" {
		return true
	}
	if strings.EqualFold(mailbox, "INBOX") && strings.EqualFold(pattern, "INBOX") {
		return true
	}
	return strings.EqualFold(mailbox, strings.Trim(pattern, `"`))
}

func matchesIMAPSearch(seq int, m *imapMsg, tokens []string) bool {
	e := m.email
	for i := 0; i < len(tokens); i++ {
		tok := strings.ToUpper(tokens[i])
		switch tok {
		case "ALL":
			continue
		case "CHARSET":
			i++
		case "UNSEEN":
			if e.IsRead {
				return false
			}
		case "SEEN":
			if !e.IsRead {
				return false
			}
		case "FLAGGED":
			if !e.IsStarred {
				return false
			}
		case "UNFLAGGED":
			if e.IsStarred {
				return false
			}
		case "DELETED":
			if !m.deleted {
				return false
			}
		case "UNDELETED":
			if m.deleted {
				return false
			}
		case "FROM":
			if i+1 < len(tokens) {
				i++
				if !strings.Contains(strings.ToLower(e.From), strings.ToLower(tokens[i])) {
					return false
				}
			}
		case "TO":
			if i+1 < len(tokens) {
				i++
				if !strings.Contains(strings.ToLower(e.To), strings.ToLower(tokens[i])) {
					return false
				}
			}
		case "SUBJECT":
			if i+1 < len(tokens) {
				i++
				if !strings.Contains(strings.ToLower(e.Subject), strings.ToLower(tokens[i])) {
					return false
				}
			}
		case "BODY", "TEXT":
			if i+1 < len(tokens) {
				i++
				needle := strings.ToLower(tokens[i])
				hay := strings.ToLower(e.Subject + "\n" + e.From + "\n" + e.To + "\n" + e.BodyText)
				if !strings.Contains(hay, needle) {
					return false
				}
			}
		case "UID":
			if i+1 < len(tokens) {
				i++
				ranges := parseIMAPSeqSet(tokens[i], true, []*imapMsg{m})
				if !seqSetContains(ranges, messageUID(e)) {
					return false
				}
			}
		case "NOT":
			if i+1 < len(tokens) {
				end := i + 2
				subTok := strings.ToUpper(tokens[i+1])
				if (subTok == "FROM" || subTok == "TO" || subTok == "SUBJECT" || subTok == "BODY" || subTok == "TEXT" || subTok == "UID") && i+2 < len(tokens) {
					end = i + 3
				}
				if matchesIMAPSearch(seq, m, tokens[i+1:end]) {
					return false
				}
				i = end - 1
			}
		default:
			if strings.ContainsAny(tok, "0123456789:") && !strings.ContainsAny(tok, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
				ranges := parseIMAPSeqSet(tok, false, []*imapMsg{m})
				if !seqSetContains(ranges, uint32(seq)) {
					return false
				}
			}
		}
	}
	return true
}

func containsFold(slice []string, target string) bool {
	for _, s := range slice {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}
