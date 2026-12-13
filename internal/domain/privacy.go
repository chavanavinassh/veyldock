package domain

import "time"

// BlockedSender represents a user-defined sender email or domain blocklist entry.
type BlockedSender struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	MailboxID string    `json:"mailboxId,omitempty"` // empty = applies across all active user aliases
	Pattern   string    `json:"pattern"`             // email ("spam@x.com") or domain ("@x.com" / "x.com")
	CreatedAt time.Time `json:"createdAt"`
}

// EmailRule automates archiving, starring, keeping, or auto-deleting incoming messages.
type EmailRule struct {
	ID              string    `json:"id"`
	UserID          string    `json:"userId"`
	MailboxID       string    `json:"mailboxId,omitempty"` // empty = applies across all active user aliases
	Name            string    `json:"name"`
	MatchFrom       string    `json:"matchFrom"`
	MatchSubject    string    `json:"matchSubject"`
	MatchOTP        bool      `json:"matchOtp"`        // matches detected verification/OTP emails
	MatchNewsletter bool      `json:"matchNewsletter"` // matches List-Unsubscribe / newsletter mail
	Action          string    `json:"action"`          // "archive" | "delete_after" | "star" | "keep" | "tag"
	TagName         string    `json:"tagName,omitempty"`
	DeleteAfterMins int       `json:"deleteAfterMins"` // used when Action == "delete_after"
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"createdAt"`
}
