// Package smtp implements the embedded SMTP server that receives incoming
// email and stores it in the database.
package smtp

import (
	"bytes"
	"io"
	"log/slog"
	"net/mail"
	"strings"

	gomail "github.com/emersion/go-message/mail"
)

// ParsedAttachment holds a single decoded attachment or inline resource from an email.
type ParsedAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
	ContentID   string
	IsInline    bool
}

// ParsedEmail holds the extracted fields from a raw MIME message.
type ParsedEmail struct {
	From        string
	Subject     string
	TextBody    string
	HTMLBody    string
	Headers     map[string]string
	Size        int64
	Raw         []byte
	Attachments []ParsedAttachment
	// Skipped reports how many attachments were dropped due to size limits.
	Skipped int
}

// ParseOptions configures MIME-level size enforcement applied after the
// SMTP-level MaxMessageBytes check.
type ParseOptions struct {
	// MaxAttachmentBytes caps each individual attachment.
	// Attachments that exceed this are logged and skipped.
	// 0 means unlimited.
	MaxAttachmentBytes int64

	// MaxTotalAttachmentBytes caps the total size of all accepted attachments.
	// Once exceeded, remaining attachments are skipped.
	// 0 means unlimited.
	MaxTotalAttachmentBytes int64

	// MaxBodyBytes caps each text/plain or text/html body part.
	// Parts that exceed this are truncated with a trailing notice appended.
	// 0 means unlimited.
	MaxBodyBytes int64
}

// Parse reads a raw email from r and extracts headers, body parts, inline media, and
// attachments, enforcing the limits in opts.
func Parse(r io.Reader, opts ParseOptions) (*ParsedEmail, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	parsed := &ParsedEmail{
		Headers: make(map[string]string),
		Size:    int64(len(raw)),
		Raw:     raw,
	}

	// Capture all RFC-5322 headers using stdlib net/mail first.
	if stdMsg, stdErr := mail.ReadMessage(bytes.NewReader(raw)); stdErr == nil {
		for k, vals := range stdMsg.Header {
			if len(vals) > 0 {
				parsed.Headers[k] = strings.Join(vals, ", ")
			}
		}
	}

	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		// Fallback: return raw bytes as plain text, respecting body limit.
		body := string(raw)
		if opts.MaxBodyBytes > 0 && int64(len(body)) > opts.MaxBodyBytes {
			body = body[:opts.MaxBodyBytes] + "\n[body truncated — exceeded limit]"
		}
		parsed.TextBody = body
		return parsed, nil
	}

	h := mr.Header
	parsed.From, _ = h.Text("From")
	parsed.Subject, _ = h.Text("Subject")

	for _, name := range []string{
		"From", "To", "Subject", "Date", "Message-ID", "Reply-To", "CC",
		"Authentication-Results", "Received-SPF", "List-Unsubscribe", "List-Unsubscribe-Post",
	} {
		if v, _ := h.Text(name); v != "" {
			parsed.Headers[name] = v
		}
	}

	var totalAttachBytes int64

	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}

		switch ph := p.Header.(type) {
		case *gomail.InlineHeader:
			ct, params, _ := ph.ContentType()
			ctLower := strings.ToLower(ct)

			if strings.HasPrefix(ctLower, "text/html") || strings.HasPrefix(ctLower, "text/plain") {
				var bodyReader io.Reader = p.Body
				truncated := false
				if opts.MaxBodyBytes > 0 {
					bodyReader = io.LimitReader(p.Body, opts.MaxBodyBytes+1)
				}
				body, _ := io.ReadAll(bodyReader)
				if opts.MaxBodyBytes > 0 && int64(len(body)) > opts.MaxBodyBytes {
					body = body[:opts.MaxBodyBytes]
					truncated = true
				}
				bodyStr := string(body)
				if truncated {
					bodyStr += "\n[body truncated — exceeded limit]"
				}

				if strings.HasPrefix(ctLower, "text/html") {
					if parsed.HTMLBody != "" {
						parsed.HTMLBody += "\n" + bodyStr
					} else {
						parsed.HTMLBody = bodyStr
					}
				} else {
					if parsed.TextBody != "" {
						parsed.TextBody += "\n" + bodyStr
					} else {
						parsed.TextBody = bodyStr
					}
				}
				continue
			}

			// Non-text inline part (e.g. cid: embedded images) — store as inline attachment.
			cid := strings.Trim(strings.TrimSpace(ph.Get("Content-ID")), "<>")
			filename := params["name"]
			if filename == "" {
				if cid != "" {
					filename = cid
				} else {
					filename = "inline-part"
				}
			}
			if ct == "" {
				ct = "application/octet-stream"
			}
			att, skipped, ok := readPartWithLimits(p.Body, filename, ct, cid, true, opts, &totalAttachBytes)
			if skipped {
				parsed.Skipped++
			} else if ok {
				parsed.Attachments = append(parsed.Attachments, att)
			}

		case *gomail.AttachmentHeader:
			ct, _, _ := ph.ContentType()
			filename, _ := ph.Filename()
			if filename == "" {
				filename = "attachment"
			}
			if ct == "" {
				ct = "application/octet-stream"
			}
			cid := strings.Trim(strings.TrimSpace(ph.Get("Content-ID")), "<>")
			att, skipped, ok := readPartWithLimits(p.Body, filename, ct, cid, false, opts, &totalAttachBytes)
			if skipped {
				parsed.Skipped++
			} else if ok {
				parsed.Attachments = append(parsed.Attachments, att)
			}
		}
	}

	return parsed, nil
}

func readPartWithLimits(
	body io.Reader,
	filename, ct, cid string,
	isInline bool,
	opts ParseOptions,
	totalAttachBytes *int64,
) (ParsedAttachment, bool, bool) {
	var attReader io.Reader = body
	if opts.MaxAttachmentBytes > 0 {
		attReader = io.LimitReader(body, opts.MaxAttachmentBytes+1)
	}
	data, _ := io.ReadAll(attReader)

	if opts.MaxAttachmentBytes > 0 && int64(len(data)) > opts.MaxAttachmentBytes {
		slog.Warn("smtp: skipping oversized attachment",
			"filename", filename,
			"size_bytes", len(data),
			"limit_bytes", opts.MaxAttachmentBytes,
		)
		return ParsedAttachment{}, true, false
	}

	if opts.MaxTotalAttachmentBytes > 0 && *totalAttachBytes+int64(len(data)) > opts.MaxTotalAttachmentBytes {
		slog.Warn("smtp: skipping attachment — total attachment budget exhausted",
			"filename", filename,
			"size_bytes", len(data),
			"total_so_far", *totalAttachBytes,
			"limit_bytes", opts.MaxTotalAttachmentBytes,
		)
		return ParsedAttachment{}, true, false
	}

	*totalAttachBytes += int64(len(data))
	return ParsedAttachment{
		Filename:    filename,
		ContentType: ct,
		Data:        data,
		ContentID:   cid,
		IsInline:    isInline,
	}, false, true
}
