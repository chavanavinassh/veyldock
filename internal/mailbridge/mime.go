package mailbridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net/mail"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// AttachmentPartInfo holds metadata for an individual rendered MIME attachment part.
type AttachmentPartInfo struct {
	Filename    string
	ContentType string
	EncodedSize int
}

// RenderedMessage holds the deterministic RFC 5322 wire representation of an email
// separated into raw headers, raw body, individual MIME part sections, and full message bytes.
type RenderedMessage struct {
	Raw             []byte
	Headers         []byte
	Body            []byte
	Parts           map[string][]byte
	AttachmentParts []AttachmentPartInfo
}

// RenderMessage builds an RFC 5322 / MIME wire message from a stored Email and its attachments.
func RenderMessage(ctx context.Context, emails domain.EmailRepository, e *domain.Email) RenderedMessage {
	var atts []*domain.AttachmentData
	if emails != nil && len(e.Attachments) > 0 {
		if loaded, err := emails.ListAttachmentsDataByEmail(ctx, e.ID); err == nil {
			atts = loaded
		}
	}

	var hdr bytes.Buffer
	var body bytes.Buffer

	msgID := findHeaderCI(e.Headers, "Message-ID")
	if msgID == "" {
		if e.MessageID != "" {
			msgID = "<" + e.MessageID + ">"
		} else {
			msgID = "<" + e.ID + "@veyldock.local>"
		}
	}

	dateStr := e.ReceivedAt.UTC().Format(time.RFC1123Z)
	if rawDate := findHeaderCI(e.Headers, "Date"); rawDate != "" {
		dateStr = sanitizeHeaderVal(rawDate)
	}

	writeHeader := func(k, v string) {
		v = sanitizeHeaderVal(v)
		if v == "" {
			return
		}
		hdr.WriteString(k)
		hdr.WriteString(": ")
		hdr.WriteString(v)
		hdr.WriteString("\r\n")
	}

	writeHeader("Date", dateStr)
	writeHeader("From", e.From)
	writeHeader("To", e.To)
	if cc := findHeaderCI(e.Headers, "Cc"); cc != "" {
		writeHeader("Cc", cc)
	}
	if rt := findHeaderCI(e.Headers, "Reply-To"); rt != "" {
		writeHeader("Reply-To", rt)
	}
	subj := sanitizeHeaderVal(e.Subject)
	if subj == "" {
		subj = "(no subject)"
	} else {
		subj = encodeRFC2047(subj)
	}
	writeHeader("Subject", subj)
	writeHeader("Message-ID", msgID)
	if irt := findHeaderCI(e.Headers, "In-Reply-To"); irt != "" {
		writeHeader("In-Reply-To", irt)
	}
	if refs := findHeaderCI(e.Headers, "References"); refs != "" {
		writeHeader("References", refs)
	}
	writeHeader("MIME-Version", "1.0")

	cleanID := sanitizeBoundary(e.ID)
	hasHTML := strings.TrimSpace(e.BodyHTML) != ""
	hasText := strings.TrimSpace(e.BodyText) != ""
	parts := make(map[string][]byte)
	var attInfos []AttachmentPartInfo

	var plainB64, htmlB64 bytes.Buffer
	writeWrappedBase64(&plainB64, []byte(e.BodyText))
	writeWrappedBase64(&htmlB64, []byte(e.BodyHTML))

	if len(atts) > 0 {
		mixedBoundary := "mt-mixed-" + cleanID
		writeHeader("Content-Type", fmt.Sprintf(`multipart/mixed; boundary="%s"`, mixedBoundary))

		body.WriteString("--" + mixedBoundary + "\r\n")
		writeBodyPartHeadersAndContent(&body, cleanID, hasText, hasHTML, e.BodyText, e.BodyHTML)

		if hasText && hasHTML {
			parts["1.1"] = plainB64.Bytes()
			parts["1.2"] = htmlB64.Bytes()
			parts["1.1.MIME"] = []byte("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
			parts["1.2.MIME"] = []byte("Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		} else if hasHTML {
			parts["1"] = htmlB64.Bytes()
			parts["1.MIME"] = []byte("Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		} else {
			parts["1"] = plainB64.Bytes()
			parts["1.MIME"] = []byte("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		}

		for idx, att := range atts {
			body.WriteString("--" + mixedBoundary + "\r\n")
			ct := sanitizeHeaderVal(att.ContentType)
			if ct == "" {
				ct = "application/octet-stream"
			}
			fname := sanitizeFilenameParam(att.Filename)
			disp := "attachment"
			if att.IsInline {
				disp = "inline"
			}
			var partHdr bytes.Buffer
			partHdr.WriteString(fmt.Sprintf("Content-Type: %s; name=\"%s\"\r\n", ct, fname))
			partHdr.WriteString(fmt.Sprintf("Content-Disposition: %s; filename=\"%s\"\r\n", disp, fname))
			if att.ContentID != "" {
				cid := strings.Trim(sanitizeHeaderVal(att.ContentID), "<>")
				if cid != "" {
					partHdr.WriteString(fmt.Sprintf("Content-ID: <%s>\r\n", cid))
				}
			}
			partHdr.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")

			var attB64 bytes.Buffer
			writeWrappedBase64(&attB64, att.Data)
			partNum := fmt.Sprintf("%d", idx+2)
			parts[partNum+".MIME"] = partHdr.Bytes()
			parts[partNum] = attB64.Bytes()

			body.Write(partHdr.Bytes())
			body.Write(attB64.Bytes())
			attInfos = append(attInfos, AttachmentPartInfo{
				Filename:    att.Filename,
				ContentType: ct,
				EncodedSize: attB64.Len(),
			})
		}
		body.WriteString("--" + mixedBoundary + "--\r\n")
	} else {
		// Top-level header holds body Content-Type / CTE.
		var ctHdr bytes.Buffer
		writeBodyPartWithSplitHeader(&ctHdr, &body, cleanID, hasText, hasHTML, e.BodyText, e.BodyHTML)
		hdr.Write(ctHdr.Bytes())

		if hasText && hasHTML {
			parts["1"] = plainB64.Bytes()
			parts["2"] = htmlB64.Bytes()
			parts["1.MIME"] = []byte("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
			parts["2.MIME"] = []byte("Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		} else if hasHTML {
			parts["1"] = htmlB64.Bytes()
		} else {
			parts["1"] = plainB64.Bytes()
		}
	}

	hdrBytes := hdr.Bytes()
	raw := make([]byte, 0, len(hdrBytes)+2+body.Len())
	raw = append(raw, hdrBytes...)
	raw = append(raw, "\r\n"...)
	raw = append(raw, body.Bytes()...)

	return RenderedMessage{
		Raw:             raw,
		Headers:         hdrBytes,
		Body:            body.Bytes(),
		Parts:           parts,
		AttachmentParts: attInfos,
	}
}

func writeBodyPartHeadersAndContent(dst *bytes.Buffer, cleanID string, hasText, hasHTML bool, textBody, htmlBody string) {
	var hdr bytes.Buffer
	var content bytes.Buffer
	writeBodyPartWithSplitHeader(&hdr, &content, cleanID, hasText, hasHTML, textBody, htmlBody)
	dst.Write(hdr.Bytes())
	dst.WriteString("\r\n")
	dst.Write(content.Bytes())
}

func writeBodyPartWithSplitHeader(hdr, body *bytes.Buffer, cleanID string, hasText, hasHTML bool, textBody, htmlBody string) {
	if hasText && hasHTML {
		altBoundary := "mt-alt-" + cleanID
		hdr.WriteString(fmt.Sprintf("Content-Type: multipart/alternative; boundary=\"%s\"\r\n", altBoundary))

		body.WriteString("--" + altBoundary + "\r\n")
		body.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
		body.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		writeWrappedBase64(body, []byte(textBody))

		body.WriteString("--" + altBoundary + "\r\n")
		body.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
		body.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		writeWrappedBase64(body, []byte(htmlBody))

		body.WriteString("--" + altBoundary + "--\r\n")
		return
	}

	if hasHTML {
		hdr.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
		hdr.WriteString("Content-Transfer-Encoding: base64\r\n")
		writeWrappedBase64(body, []byte(htmlBody))
		return
	}

	hdr.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	hdr.WriteString("Content-Transfer-Encoding: base64\r\n")
	writeWrappedBase64(body, []byte(textBody))
}

func writeWrappedBase64(dst *bytes.Buffer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		dst.WriteString(enc[:76])
		dst.WriteString("\r\n")
		enc = enc[76:]
	}
	if len(enc) > 0 {
		dst.WriteString(enc)
		dst.WriteString("\r\n")
	}
	dst.WriteString("\r\n")
}

// ExtractHeaderFields filters raw CRLF headers to either only named fields (include=true)
// or all except named fields (include=false) per IMAP RFC 3501 BODY[HEADER.FIELDS].
func ExtractHeaderFields(headersBytes []byte, fields []string, include bool) []byte {
	want := make(map[string]bool, len(fields))
	for _, f := range fields {
		want[strings.ToLower(strings.TrimSpace(f))] = true
	}

	lines := bytes.Split(headersBytes, []byte("\r\n"))
	var out bytes.Buffer
	keepCur := false

	for _, line := range lines {
		if len(line) == 0 {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if keepCur {
				out.Write(line)
				out.WriteString("\r\n")
			}
			continue
		}
		colon := bytes.IndexByte(line, ':')
		if colon <= 0 {
			keepCur = false
			continue
		}
		name := strings.ToLower(string(bytes.TrimSpace(line[:colon])))
		matched := want[name]
		keepCur = (include && matched) || (!include && !matched)
		if keepCur {
			out.Write(line)
			out.WriteString("\r\n")
		}
	}
	out.WriteString("\r\n")
	return out.Bytes()
}

// FormatEnvelope serializes an IMAP RFC 3501 ENVELOPE list for FETCH ENVELOPE.
func FormatEnvelope(e *domain.Email) string {
	dateStr := e.ReceivedAt.UTC().Format(time.RFC1123Z)
	if raw := findHeaderCI(e.Headers, "Date"); raw != "" {
		dateStr = sanitizeHeaderVal(raw)
	}
	subj := sanitizeHeaderVal(e.Subject)
	msgID := findHeaderCI(e.Headers, "Message-ID")
	if msgID == "" {
		if e.MessageID != "" {
			msgID = "<" + e.MessageID + ">"
		} else {
			msgID = "<" + e.ID + "@veyldock.local>"
		}
	}
	irt := findHeaderCI(e.Headers, "In-Reply-To")

	fromList := formatIMAPAddressList(e.From)
	toList := formatIMAPAddressList(e.To)
	ccList := formatIMAPAddressList(findHeaderCI(e.Headers, "Cc"))
	replyToList := fromList
	if rt := findHeaderCI(e.Headers, "Reply-To"); rt != "" {
		replyToList = formatIMAPAddressList(rt)
	}

	return fmt.Sprintf("(%s %s %s %s %s %s %s NIL %s %s)",
		imapNString(dateStr),
		imapNString(encodeRFC2047(subj)),
		fromList,
		fromList,
		replyToList,
		toList,
		ccList,
		imapNString(irt),
		imapNString(msgID),
	)
}

func formatIMAPAddressList(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "NIL"
	}
	addrs, err := mail.ParseAddressList(raw)
	if err != nil || len(addrs) == 0 {
		// Fallback single address split on '@'
		if addr, err2 := mail.ParseAddress(raw); err2 == nil {
			addrs = []*mail.Address{addr}
		} else {
			mailbox, host, ok := strings.Cut(strings.Trim(raw, "<> "), "@")
			if !ok {
				mailbox = raw
				host = "localhost"
			}
			return fmt.Sprintf("((NIL NIL %s %s))", imapNString(mailbox), imapNString(host))
		}
	}

	var sb strings.Builder
	sb.WriteByte('(')
	for _, a := range addrs {
		mailbox, host, ok := strings.Cut(a.Address, "@")
		if !ok {
			mailbox = a.Address
			host = "localhost"
		}
		sb.WriteString(fmt.Sprintf("(%s NIL %s %s)",
			imapNString(a.Name),
			imapNString(mailbox),
			imapNString(host),
		))
	}
	sb.WriteByte(')')
	return sb.String()
}

func imapNString(s string) string {
	if s == "" {
		return "NIL"
	}
	s = sanitizeHeaderVal(s)
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func encodeRFC2047(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}

func findHeaderCI(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func sanitizeHeaderVal(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func sanitizeFilenameParam(s string) string {
	s = sanitizeHeaderVal(s)
	s = strings.ReplaceAll(s, `"`, `'`)
	if s == "" {
		return "attachment"
	}
	return s
}

func sanitizeBoundary(id string) string {
	var b strings.Builder
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "boundary"
	}
	return b.String()
}
