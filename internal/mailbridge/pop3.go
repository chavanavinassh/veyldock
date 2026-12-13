package mailbridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// POP3Server serves an optional POP3 (RFC 1939 + STLS + UIDL + TOP) bridge
// backed by per-user app passwords and active user mailboxes.
type POP3Server struct {
	addr    string
	backend *Backend

	mu     sync.Mutex
	ln     net.Listener
	closed bool
	conns  map[net.Conn]struct{}
	wg     sync.WaitGroup
}

// NewPOP3Server creates a POP3Server listening on addr.
func NewPOP3Server(addr string, b *Backend) *POP3Server {
	return &POP3Server{
		addr:    addr,
		backend: b,
		conns:   make(map[net.Conn]struct{}),
	}
}

// ListenAndServe accepts POP3 client connections until Close is called.
func (s *POP3Server) ListenAndServe() error {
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

// Close shuts down the POP3 listener and active connections.
func (s *POP3Server) Close() error {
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

func (s *POP3Server) trackConn(c net.Conn, add bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if add {
		s.conns[c] = struct{}{}
	} else {
		delete(s.conns, c)
	}
}

type pop3Msg struct {
	email    *domain.Email
	deleted  bool
	rendered *RenderedMessage
}

func (s *POP3Server) serveConn(conn net.Conn) {
	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	isTLS := false
	userLogin := ""
	var authedUser *domain.User
	var msgs []*pop3Msg

	writeLine := func(line string) error {
		if _, err := rw.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return rw.Flush()
	}

	writeDotStuffed := func(data []byte) error {
		lines := bytes.Split(data, []byte("\n"))
		for i, line := range lines {
			line = bytes.TrimSuffix(line, []byte("\r"))
			if i == len(lines)-1 && len(line) == 0 {
				continue
			}
			if bytes.HasPrefix(line, []byte(".")) {
				_, _ = rw.WriteString(".")
			}
			_, _ = rw.Write(line)
			_, _ = rw.WriteString("\r\n")
		}
		_, _ = rw.WriteString(".\r\n")
		return rw.Flush()
	}

	ensureRendered := func(m *pop3Msg) RenderedMessage {
		if m.rendered == nil {
			r := RenderMessage(context.Background(), s.backend.Emails, m.email)
			m.rendered = &r
		}
		return *m.rendered
	}

	_ = writeLine("+OK VeylDock POP3 server ready")

	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		rawLine, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line := strings.TrimRight(rawLine, "\r\n")
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToUpper(strings.TrimSpace(cmd))
		arg = strings.TrimSpace(arg)

		switch cmd {
		case "CAPA":
			_ = writeLine("+OK Capability list follows")
			_ = writeLine("USER")
			_ = writeLine("UIDL")
			_ = writeLine("TOP")
			_ = writeLine("RESP-CODES")
			if !isTLS && s.backend.TLSConfig != nil {
				_ = writeLine("STLS")
			}
			_ = writeLine("IMPLEMENTATION VeylDock")
			_ = writeLine(".")

		case "NOOP":
			_ = writeLine("+OK")

		case "QUIT":
			if authedUser != nil {
				ctx := context.Background()
				for _, m := range msgs {
					if m.deleted {
						if err := s.backend.ExpungeEmail(ctx, m.email, "INBOX"); err != nil {
							slog.Warn("pop3: failed to move deleted email to trash", "id", m.email.ID, "error", err)
						}
					}
				}
			}
			_ = writeLine("+OK VeylDock POP3 signing off")
			return

		case "STLS":
			if isTLS || s.backend.TLSConfig == nil {
				_ = writeLine("-ERR TLS not available")
				continue
			}
			if err := writeLine("+OK Begin TLS negotiation"); err != nil {
				return
			}
			tlsConn := tls.Server(conn, s.backend.TLSConfig)
			if err := tlsConn.Handshake(); err != nil {
				slog.Warn("pop3: TLS handshake failed", "error", err)
				return
			}
			conn = tlsConn
			rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
			isTLS = true

		case "USER":
			if authedUser != nil {
				_ = writeLine("-ERR Already authenticated")
				continue
			}
			if arg == "" {
				_ = writeLine("-ERR Missing username")
				continue
			}
			userLogin = arg
			_ = writeLine("+OK User accepted")

		case "PASS":
			if authedUser != nil {
				_ = writeLine("-ERR Already authenticated")
				continue
			}
			if userLogin == "" || arg == "" {
				_ = writeLine("-ERR USER required before PASS")
				continue
			}
			u, err := s.backend.Authenticate(context.Background(), userLogin, arg)
			if err != nil {
				_ = writeLine("-ERR [AUTH] Authentication failed")
				continue
			}
			loaded, err := s.backend.LoadFolderEmails(context.Background(), u.ID, "INBOX")
			if err != nil {
				_ = writeLine("-ERR Unable to open mailbox")
				continue
			}
			authedUser = u
			msgs = make([]*pop3Msg, len(loaded))
			for i, em := range loaded {
				msgs[i] = &pop3Msg{email: em}
			}
			_ = writeLine(fmt.Sprintf("+OK Mailbox ready (%d messages)", len(msgs)))

		default:
			if authedUser == nil {
				_ = writeLine("-ERR Authenticate first")
				continue
			}
			switch cmd {
			case "STAT":
				var count int
				var totalBytes int64
				for _, m := range msgs {
					if m.deleted {
						continue
					}
					count++
					totalBytes += int64(len(ensureRendered(m).Raw))
				}
				_ = writeLine(fmt.Sprintf("+OK %d %d", count, totalBytes))

			case "LIST":
				if arg == "" {
					var count int
					var totalBytes int64
					for _, m := range msgs {
						if !m.deleted {
							count++
							totalBytes += int64(len(ensureRendered(m).Raw))
						}
					}
					_ = writeLine(fmt.Sprintf("+OK %d messages (%d octets)", count, totalBytes))
					for i, m := range msgs {
						if !m.deleted {
							_ = writeLine(fmt.Sprintf("%d %d", i+1, len(ensureRendered(m).Raw)))
						}
					}
					_ = writeLine(".")
				} else {
					idx, ok := parsePOP3Index(arg, msgs)
					if !ok {
						_ = writeLine("-ERR No such message")
						continue
					}
					_ = writeLine(fmt.Sprintf("+OK %d %d", idx+1, len(ensureRendered(msgs[idx]).Raw)))
				}

			case "UIDL":
				if arg == "" {
					_ = writeLine("+OK unique-id listing follows")
					for i, m := range msgs {
						if !m.deleted {
							_ = writeLine(fmt.Sprintf("%d %s", i+1, m.email.ID))
						}
					}
					_ = writeLine(".")
				} else {
					idx, ok := parsePOP3Index(arg, msgs)
					if !ok {
						_ = writeLine("-ERR No such message")
						continue
					}
					_ = writeLine(fmt.Sprintf("+OK %d %s", idx+1, msgs[idx].email.ID))
				}

			case "RETR":
				idx, ok := parsePOP3Index(arg, msgs)
				if !ok {
					_ = writeLine("-ERR No such message")
					continue
				}
				r := ensureRendered(msgs[idx])
				_ = writeLine(fmt.Sprintf("+OK %d octets", len(r.Raw)))
				_ = writeDotStuffed(r.Raw)
				if !msgs[idx].email.IsRead {
					tr := true
					msgs[idx].email.IsRead = true
					_ = s.backend.UpdateFlags(context.Background(), msgs[idx].email, domain.EmailFlagsPatch{IsRead: &tr})
				}

			case "TOP":
				msgArg, linesArg, hasLines := strings.Cut(arg, " ")
				idx, ok := parsePOP3Index(msgArg, msgs)
				nLines, errN := strconv.Atoi(strings.TrimSpace(linesArg))
				if !ok || !hasLines || errN != nil || nLines < 0 {
					_ = writeLine("-ERR Invalid TOP arguments")
					continue
				}
				r := ensureRendered(msgs[idx])
				var buf bytes.Buffer
				buf.Write(r.Headers)
				buf.WriteString("\r\n")
				bodyLines := bytes.Split(r.Body, []byte("\n"))
				if nLines > len(bodyLines) {
					nLines = len(bodyLines)
				}
				for i := 0; i < nLines; i++ {
					ln := bytes.TrimSuffix(bodyLines[i], []byte("\r"))
					buf.Write(ln)
					buf.WriteString("\r\n")
				}
				_ = writeLine("+OK top of message follows")
				_ = writeDotStuffed(buf.Bytes())

			case "DELE":
				idx, ok := parsePOP3Index(arg, msgs)
				if !ok {
					_ = writeLine("-ERR No such message")
					continue
				}
				msgs[idx].deleted = true
				_ = writeLine("+OK Marked for deletion")

			case "RSET":
				for _, m := range msgs {
					m.deleted = false
				}
				_ = writeLine("+OK Deletion marks cleared")

			default:
				_ = writeLine("-ERR Unknown command")
			}
		}
	}
}

func parsePOP3Index(arg string, msgs []*pop3Msg) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil || n < 1 || n > len(msgs) {
		return -1, false
	}
	if msgs[n-1].deleted {
		return -1, false
	}
	return n - 1, true
}
