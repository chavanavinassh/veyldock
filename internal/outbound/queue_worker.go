package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/google/uuid"
)

var retrySchedule = []time.Duration{
	1 * time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	1 * time.Hour,
	4 * time.Hour,
}

type queuedAlertPayload struct {
	ChannelID string `json:"channelId"`
	AliasAddr string `json:"aliasAddr"`
	AliasLbl  string `json:"aliasLabel"`
	EmailID   string `json:"emailId"`
	From      string `json:"from"`
	To        string `json:"to"`
	Subject   string `json:"subject"`
	Snippet   string `json:"snippet"`
	OTP       string `json:"otp"`
	Received  string `json:"receivedAt"`
}

// StartWorker runs the persistent outbound delivery & retry queue loop until ctx is cancelled.
func (s *Service) StartWorker(ctx context.Context) {
	if s == nil || s.queue == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		ticks := 0

		// Drain any pending jobs immediately after startup/restart.
		s.processDueQueue(ctx)

		for {
			select {
			case <-ctx.Done():
				return
			case <-s.wakeCh:
				s.processDueQueue(ctx)
			case <-ticker.C:
				ticks++
				s.processDueQueue(ctx)
				if ticks%360 == 0 { // ~1 hour
					_, _ = s.queue.PruneCompleted(ctx, 7*24*time.Hour)
				}
			}
		}
	}()
}

// TriggerRetryNow resets a failed/pending job to run immediately and wakes the queue worker.
func (s *Service) TriggerRetryNow(ctx context.Context, id string) error {
	if s.queue == nil {
		return errors.New("queue store is not enabled")
	}
	if err := s.queue.RetryNow(ctx, id); err != nil {
		return err
	}
	s.wakeWorker()
	return nil
}

func (s *Service) wakeWorker() {
	if s == nil || s.wakeCh == nil {
		return
	}
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *Service) processDueQueue(ctx context.Context) {
	if s.queue == nil {
		return
	}
	jobs, err := s.queue.ClaimDue(ctx, time.Now().UTC(), 20)
	if err != nil {
		slog.Warn("outbound queue: claim failed", "error", err)
		return
	}
	for _, job := range jobs {
		runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		err := s.executeJob(runCtx, job)
		cancel()

		if err == nil {
			_ = s.queue.MarkSent(ctx, job.ID)
			continue
		}

		attempts := job.Attempts + 1
		permanent := IsPermanentError(err)
		if permanent || attempts >= job.MaxAttempts {
			_ = s.queue.MarkFailed(ctx, job.ID, err.Error(), attempts)
			slog.Warn("outbound queue: permanent failure", "job", job.ID, "kind", job.Kind, "attempts", attempts, "error", err)
			if job.Kind != domain.JobKindAlert {
				s.recordBounce(ctx, job, err.Error())
			}
			continue
		}

		delay := retrySchedule[len(retrySchedule)-1]
		if attempts-1 < len(retrySchedule) {
			delay = retrySchedule[attempts-1]
		}
		nextRun := time.Now().UTC().Add(delay)
		_ = s.queue.MarkRetry(ctx, job.ID, err.Error(), attempts, nextRun)
		slog.Info("outbound queue: scheduled retry", "job", job.ID, "kind", job.Kind, "attempt", attempts, "next_run", nextRun, "error", err)
	}
}

func (s *Service) executeJob(ctx context.Context, job *domain.OutboundJob) error {
	if job.Kind == domain.JobKindAlert {
		return s.executeAlertJob(ctx, job)
	}

	raw := []byte(job.RawMIME)
	if len(raw) == 0 || len(job.Recipients) == 0 {
		return &DeliveryError{Permanent: true, Err: errors.New("queued job missing MIME payload or recipients")}
	}

	if NormalizeDeliveryMode(job.DeliveryMode) == domain.DeliveryModeDirectMX {
		return SendDirectMX(ctx, s.effectiveHELO(), job.EnvelopeFrom, job.Recipients, raw)
	}

	relay, err := s.resolveRelayForJob(ctx, job)
	if err != nil {
		return err
	}
	return SendRawViaRelay(ctx, relay, job.EnvelopeFrom, job.Recipients, raw)
}

func (s *Service) resolveRelayForJob(ctx context.Context, job *domain.OutboundJob) (*domain.SMTPRelay, error) {
	if job.RelayOwnerKey != "" {
		if strings.HasPrefix(job.RelayOwnerKey, "user:") && s.relays != nil {
			uid := strings.TrimPrefix(job.RelayOwnerKey, "user:")
			if r, err := s.relays.GetForUser(ctx, uid); err == nil && r != nil && r.Enabled && r.Host != "" {
				return r, nil
			}
		} else if job.RelayOwnerKey == "global" && s.relays != nil {
			if r, err := s.relays.GetGlobal(ctx); err == nil && r != nil && r.Enabled && r.Host != "" {
				return r, nil
			}
		}
	}
	relay, mode, _, err := s.ResolveDelivery(ctx, job.UserID)
	if err != nil {
		return nil, err
	}
	if mode == domain.DeliveryModeDirectMX {
		return nil, nil
	}
	if relay == nil {
		return nil, errors.New("no active outbound SMTP relay available for retry")
	}
	return relay, nil
}

func (s *Service) executeAlertJob(ctx context.Context, job *domain.OutboundJob) error {
	if s.alerts == nil {
		return &DeliveryError{Permanent: true, Err: errors.New("notification repository unavailable")}
	}
	ch, err := s.alerts.FindByID(ctx, job.ChannelID)
	if err != nil {
		return err
	}
	if ch == nil || !ch.Enabled {
		// Channel deleted or paused — nothing left to retry.
		return nil
	}
	var p queuedAlertPayload
	if err := json.Unmarshal([]byte(job.PayloadJSON), &p); err != nil {
		return &DeliveryError{Permanent: true, Err: err}
	}
	recTime, _ := time.Parse(time.RFC3339Nano, p.Received)
	if recTime.IsZero() {
		recTime = time.Now().UTC()
	}
	mb := &domain.Mailbox{Address: p.AliasAddr, Label: p.AliasLbl}
	email := &domain.Email{
		ID:         p.EmailID,
		From:       p.From,
		To:         p.To,
		Subject:    p.Subject,
		BodyText:   p.Snippet,
		ReceivedAt: recTime,
	}
	return s.dispatchChannel(ctx, ch, mb, email, p.OTP)
}

// recordBounce creates an RFC-style local Delivery Status Notification (DSN) inside the sender's mailbox.
func (s *Service) recordBounce(ctx context.Context, job *domain.OutboundJob, reason string) {
	if s.emails == nil || job.MailboxID == "" {
		return
	}
	mbAddr := job.FromAddr
	mbLabel := ""
	if s.mailboxes != nil {
		if mb, err := s.mailboxes.FindByID(ctx, job.MailboxID); err == nil && mb != nil {
			mbAddr = mb.Address
			mbLabel = mb.Label
		}
	}
	if mbAddr == "" {
		return
	}

	defDomain := "veyldock.local"
	if s.domains != nil {
		defDomain = s.domains.DefaultDomain()
	}
	daemonAddr := fmt.Sprintf("Mail Delivery Subsystem <mailer-daemon@%s>", defDomain)
	rcptList := strings.Join(job.Recipients, ", ")
	bodyText := fmt.Sprintf(
		"This is the mail delivery subsystem at VeylDock.\n\n"+
			"I'm sorry to have to inform you that your message could not be delivered to one or more recipients.\n\n"+
			"Subject: %s\n"+
			"Recipients: %s\n"+
			"Delivery mode: %s\n"+
			"Attempts: %d\n\n"+
			"Diagnostic reason:\n%s\n",
		coalesceNonEmpty(job.Subject, "(no subject)"),
		rcptList,
		job.DeliveryMode,
		job.Attempts+1,
		reason,
	)

	bounceEmail := &domain.Email{
		ID:           uuid.NewString(),
		MailboxID:    job.MailboxID,
		MailboxLabel: mbLabel,
		From:         daemonAddr,
		To:           mbAddr,
		Subject:      "Undelivered Mail Returned to Sender: " + coalesceNonEmpty(job.Subject, "(no subject)"),
		BodyText:     bodyText,
		Headers: map[string]string{
			"From":                        daemonAddr,
			"To":                          mbAddr,
			"Subject":                     "Undelivered Mail Returned to Sender: " + coalesceNonEmpty(job.Subject, "(no subject)"),
			"Auto-Submitted":              "auto-replied",
			"X-Failed-Recipients":         rcptList,
			"X-VeylDock-Delivery-Failure": "1",
		},
		Size:       int64(len(bodyText)),
		IsRead:     false,
		ReceivedAt: time.Now().UTC(),
	}
	if err := s.emails.Save(ctx, bounceEmail); err == nil && s.hub != nil {
		s.hub.BroadcastNewEmail(mbAddr, bounceEmail)
	}
}
