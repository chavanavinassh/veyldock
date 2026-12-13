package domain

import "time"

// Attachment is the metadata for a file attachment or inline resource on an email.
// Binary data is stored separately and served via a download endpoint.
type Attachment struct {
	ID             string `json:"id"`
	EmailID        string `json:"emailId"`
	Filename       string `json:"filename"`
	ContentType    string `json:"contentType"`
	Size           int64  `json:"size"`
	ContentID      string `json:"contentId,omitempty"`
	IsInline       bool   `json:"isInline,omitempty"`
	StorageBackend string `json:"storageBackend,omitempty"`
	StorageKey     string `json:"-"`
}

// AttachmentInput is the write-side model used when saving an attachment.
// Data is included here but is never serialised to JSON responses.
type AttachmentInput struct {
	Filename       string
	ContentType    string
	Data           []byte
	ContentID      string
	IsInline       bool
	StorageBackend string
	StorageKey     string
}

// AttachmentData extends Attachment with the binary payload for downloads.
type AttachmentData struct {
	Attachment
	Data []byte
}

// Email represents a received email message stored in a mailbox.
type Email struct {
	ID           string            `json:"id"`
	MailboxID    string            `json:"mailboxId"`
	MailboxLabel string            `json:"mailboxLabel,omitempty"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Subject      string            `json:"subject"`
	BodyText     string            `json:"bodyText"`
	BodyHTML     string            `json:"bodyHtml"`
	Headers      map[string]string `json:"headers"`
	Size         int64             `json:"size"`
	IsRead       bool              `json:"isRead"`
	IsStarred    bool              `json:"isStarred"`
	IsArchived   bool              `json:"isArchived"`
	IsTrashed    bool              `json:"isTrashed"`
	IsSent       bool              `json:"isSent,omitempty"`
	Tags         []string          `json:"tags,omitempty"`
	MessageID    string            `json:"messageId,omitempty"`
	ThreadID     string            `json:"threadId,omitempty"`
	IMAPUID      uint32            `json:"-"`
	TrashedAt    *time.Time        `json:"trashedAt,omitempty"`
	AutoDeleteAt *time.Time        `json:"autoDeleteAt,omitempty"`
	ReceivedAt   time.Time         `json:"receivedAt"`
	Attachments  []*Attachment     `json:"attachments,omitempty"`
}

// EmailFlagsPatch represents a partial state update for one or more emails.
type EmailFlagsPatch struct {
	IsRead     *bool    `json:"isRead,omitempty"`
	IsStarred  *bool    `json:"isStarred,omitempty"`
	IsArchived *bool    `json:"isArchived,omitempty"`
	IsTrashed  *bool    `json:"isTrashed,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	AddTag     string   `json:"addTag,omitempty"`
	RemoveTag  string   `json:"removeTag,omitempty"`
}

// EmailSearchFilter controls server-side email querying across a user's mailboxes.
type EmailSearchFilter struct {
	Query          string
	Archived       string // "all" (default), "false", or "true"
	Trashed        string // "false" (default), "true", or "all"
	Sent           string // "all" (default), "false", or "true"
	Tag            string
	Starred        *bool
	IsRead         *bool
	HasAttachments bool
	MailboxAddress string
	Limit          int
	Offset         int
}

// DraftAttachment represents an attached file serialized inside a server-synced draft.
type DraftAttachment struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	DataBase64  string `json:"dataBase64"`
}

// Draft represents an auto-saved outgoing message draft belonging to a user.
type Draft struct {
	ID                 string            `json:"id"`
	UserID             string            `json:"userId"`
	MailboxID          string            `json:"mailboxId,omitempty"`
	FromAddress        string            `json:"fromAddress"`
	Mode               string            `json:"mode"` // "compose" | "reply" | "forward"
	To                 []string          `json:"to"`
	CC                 []string          `json:"cc"`
	BCC                []string          `json:"bcc"`
	Subject            string            `json:"subject"`
	BodyText           string            `json:"bodyText"`
	BodyHTML           string            `json:"bodyHtml"`
	ReplyToEmailID     string            `json:"replyToEmailId,omitempty"`
	ForwardEmailID     string            `json:"forwardEmailId,omitempty"`
	IncludeAttachments bool              `json:"includeAttachments"`
	Attachments        []DraftAttachment `json:"attachments,omitempty"`
	CreatedAt          time.Time         `json:"createdAt"`
	UpdatedAt          time.Time         `json:"updatedAt"`
}

// ContactSuggestion represents an autocomplete contact derived from recent emails.
type ContactSuggestion struct {
	Email      string    `json:"email"`
	Name       string    `json:"name,omitempty"`
	LastUsedAt time.Time `json:"lastUsedAt"`
}

// Snippet returns a short preview of the email body (max 160 chars).
func (e *Email) Snippet() string {
	body := e.BodyText
	if body == "" {
		body = e.BodyHTML
	}
	if len(body) > 160 {
		return body[:160] + "…"
	}
	return body
}
