package telegram

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
	"github.com/yohanc3/resumemaxxer/internal/config"
	"github.com/yohanc3/resumemaxxer/internal/llm"
	"github.com/yohanc3/resumemaxxer/internal/metrics"
	resumehandler "github.com/yohanc3/resumemaxxer/internal/resume-handler"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

type TelegramHandler struct {
	db                     *sql.DB
	objectStorage          objectstorage.ObjectStorage
	bot                    *tgbotapi.BotAPI
	resumeHandler          *resumehandler.ResumeHandler
	wg                     sync.WaitGroup
	sem                    chan struct{}
	currentSignupQueueJobs map[string]*SignupQueueJob
	SIGNUP_WORKER_LENGTH   int
	// Run processes commands and callbacks in order. Workers never access these drafts.
	settings map[int64]*settingsDraft
}

type SignupQueueJob struct {
	id                  string
	subscriberID        string
	chatID              int64
	telegramDocumentURL string
	status              string
	objectKey           string
	filename            string
}

func NewTelegramHandler(
	db *sql.DB,
	objectStorage objectstorage.ObjectStorage,
	bot *tgbotapi.BotAPI,
	resumeHandler *resumehandler.ResumeHandler,
	SIGNUP_WORKER_LENGTH int,
) *TelegramHandler {

	c := make(map[string]*SignupQueueJob, SIGNUP_WORKER_LENGTH)

	return &TelegramHandler{
		db:                     db,
		objectStorage:          objectStorage,
		bot:                    bot,
		resumeHandler:          resumeHandler,
		currentSignupQueueJobs: c,
		settings:               make(map[int64]*settingsDraft),
		SIGNUP_WORKER_LENGTH:   SIGNUP_WORKER_LENGTH,
	}
}

func (t *TelegramHandler) Run(ctx context.Context, updatesChannel tgbotapi.UpdatesChannel) error {

	ctx, cancel := context.WithCancel(ctx)
	var alerts sync.WaitGroup
	alerts.Go(func() { t.pollAlerts(ctx) })
	defer alerts.Wait()
	defer cancel()

	workerChan := make(chan error, 1)

	go func() {
		if err := t.startWorkers(ctx, t.SIGNUP_WORKER_LENGTH); err != nil {
			workerChan <- err
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case update, ok := <-updatesChannel:
			if !ok {
				return fmt.Errorf("updates channel closed")
			}

			switch {

			// Process taps in order so Save cannot overtake the last selection.
			case update.CallbackQuery != nil:
				if err := t.handleUserPreferencesCallback(ctx, update.CallbackQuery); err != nil {
					slog.ErrorContext(ctx, "error handling preferences", "error", err)
				}

			case update.Message != nil && update.Message.IsCommand() && update.Message.Command() == "settings":
				if err := t.openSettings(ctx, update.Message); err != nil {
					slog.ErrorContext(ctx, "error opening settings", "error", err)
				}

			// Preserve Telegram update order when two uploads arrive together.
			case update.Message != nil:
				err := t.enqueueSignup(ctx, update)
				if err != nil {
					slog.ErrorContext(
						ctx,
						"error when signing user up",
						slog.String("error", err.Error()),
					)
				}

			}

		case workerChanError := <-workerChan:
			close(workerChan)
			return workerChanError
		}
	}
}

func (t *TelegramHandler) startWorkers(ctx context.Context, workersLength int) error {
	signupQueueJobChannel := make(chan *SignupQueueJob, workersLength)
	defer close(signupQueueJobChannel)

	completedSignupQueueJobChannel := make(chan string, workersLength)

	for workerID := range workersLength {
		go t.startWorker(ctx, workerID, signupQueueJobChannel, completedSignupQueueJobChannel)
	}

	ticker := time.NewTicker(time.Second * 5)
	defer ticker.Stop()

	for {
		select {

		case <-ctx.Done():
			return ctx.Err()

		case <-ticker.C:
			batch, err := t.getSignupQueueJobs(ctx)
			if err != nil {
				return err
			}

			for _, job := range batch {
				t.currentSignupQueueJobs[job.id] = job

				select {
				case signupQueueJobChannel <- job:
				case <-ctx.Done():
					return ctx.Err()
				}
			}

			t.updateSignupQueueMetrics(ctx)

		case id := <-completedSignupQueueJobChannel:
			delete(t.currentSignupQueueJobs, id)
		}
	}
}

func (t *TelegramHandler) updateSignupQueueMetrics(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	// Only count runnable signups that the poller hasn't assigned to a worker.
	// MIN finds the oldest enqueue time. EXTRACT returns its age in seconds,
	// and COALESCE returns zero when there are no waiting jobs.
	activeIDs := slices.Collect(maps.Keys(t.currentSignupQueueJobs))
	var depth, age float64
	err := t.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(EXTRACT(EPOCH FROM NOW() - MIN(queued_at)), 0)
		FROM subscription_queue q JOIN subscribers s ON s.id=q.subscriber_id
		WHERE s.legacy_chat_id IS NULL AND q.failures<3 AND status IN ('archive', 'parse_resume_text', 'send_preferences_request', 'notify_user')
		  AND NOT (q.id = ANY(COALESCE($1::uuid[], '{}'::uuid[])))
	`, pq.Array(activeIDs)).Scan(&depth, &age)
	if err != nil {
		slog.ErrorContext(ctx, "could not measure signup queue", "error", err)
		return
	}
	metrics.SignupQueueDepth.Set(depth)
	metrics.OldestSignupJobAge.Set(age)
}

func (t *TelegramHandler) startWorker(
	ctx context.Context,
	workerID int,
	signupQueueJobChannel chan *SignupQueueJob,
	completedSignupQueueJobChannel chan string,
) error {

	for signupQueueJob := range signupQueueJobChannel {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		metrics.SignupActiveWorkers.Inc()
		err := t.handleSignup(ctx, signupQueueJob)
		metrics.SignupActiveWorkers.Dec()
		if err != nil {
			if ctx.Err() == nil {
				if failureErr := t.failSignup(ctx, signupQueueJob); failureErr != nil {
					slog.ErrorContext(ctx, "could not record signup failure", "error", failureErr)
				}
			}
			slog.ErrorContext(
				ctx,
				"error when handling signup",
				slog.Int("workerID", workerID),
				slog.String("error", err.Error()),
			)
		}

		select {
		case completedSignupQueueJobChannel <- signupQueueJob.id:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	slog.InfoContext(ctx, "worker shutting down", slog.Int("workerID", workerID))
	return nil
}

func (t *TelegramHandler) enqueueSignup(
	ctx context.Context,
	update tgbotapi.Update,
) error {

	if update.Message == nil {
		return fmt.Errorf("message received is nil")
	}

	msg := update.Message
	if msg.Chat == nil || !msg.Chat.IsPrivate() || msg.From == nil || msg.From.ID != msg.Chat.ID {
		return nil
	}
	if msg.Command() == "start" && strings.HasPrefix(msg.CommandArguments(), "link_") {
		return t.linkBot(ctx, msg)
	}
	if msg.Command() == "start" {
		_, err := t.bot.Send(
			tgbotapi.NewMessage(update.Message.Chat.ID, "Send your resume (PDF) to start!"),
		)
		if err != nil {
			return err
		}

		return nil
	}

	// Skip if message doesnt contain a document
	if update.Message.Document == nil {
		_, err := t.bot.Send(
			tgbotapi.NewMessage(
				update.Message.Chat.ID,
				"I couldn't understand that command/message.",
			),
		)
		if err != nil {
			return err
		}

		return nil
	}

	chatID := msg.Chat.ID
	if msg.Document.MimeType != "application/pdf" && !strings.HasSuffix(strings.ToLower(msg.Document.FileName), ".pdf") {
		_, err := t.bot.Send(tgbotapi.NewMessage(chatID, "Please upload your resume as a PDF."))
		return err
	}
	fileURL, err := t.bot.GetFileDirectURL(update.Message.Document.FileID)
	if err != nil {
		return fmt.Errorf(
			"error when getting direct file url when enqueing update: %w",
			err,
		)
	}

	if err := t.restartTelegram(ctx, chatID, msg.From.ID, fileURL); err != nil {
		return err
	}
	delete(t.settings, chatID)
	return nil
}

func (t *TelegramHandler) getSignupQueueJobs(ctx context.Context) ([]*SignupQueueJob, error) {

	remainingWorkerSize := t.SIGNUP_WORKER_LENGTH - len(t.currentSignupQueueJobs)

	// If the remaining worker size is 0, the poller can't distribute more work to workers
	// through channel (full), and workers can't return on completion by pushing to completion channel (full)
	// resulting in deadlock
	if remainingWorkerSize == 0 {
		return nil, nil
	}

	rows, err := t.db.QueryContext(ctx, `
			SELECT q.id, q.subscriber_id, q.status, COALESCE(q.telegram_document_url,''),
				   COALESCE(s.chat_id,0), COALESCE(r.object_key, ''), COALESCE(r.filename, '')
			FROM subscription_queue as q
			LEFT JOIN resumes AS r ON r.subscriber_id = q.subscriber_id
			JOIN subscribers AS s ON s.id = q.subscriber_id
				WHERE s.legacy_chat_id IS NULL AND q.failures<3 AND q.status IN ('archive', 'parse_resume_text','send_preferences_request', 'notify_user')
				AND NOT (q.id = ANY (COALESCE($1::uuid[], '{}'::uuid[])))
			FOR UPDATE of q SKIP LOCKED
			LIMIT $2
	`, pq.Array(slices.Collect(maps.Keys(t.currentSignupQueueJobs))), remainingWorkerSize)

	if err != nil {
		return nil, fmt.Errorf("error when selecting signup jobs: %w", err)
	}

	defer rows.Close()

	var signupQueueJobs []*SignupQueueJob

	for rows.Next() {
		signupQueueJob := &SignupQueueJob{}

		err := rows.Scan(
			&signupQueueJob.id,
			&signupQueueJob.subscriberID,
			&signupQueueJob.status,
			&signupQueueJob.telegramDocumentURL,
			&signupQueueJob.chatID,
			&signupQueueJob.objectKey,
			&signupQueueJob.filename,
		)

		if err != nil {
			return nil, fmt.Errorf("error when scanning row: %w", err)
		}

		signupQueueJobs = append(signupQueueJobs, signupQueueJob)
	}

	err = rows.Close()
	if err != nil {
		return nil, err
	}

	err = rows.Err()
	if err != nil {
		return nil, err
	}

	return signupQueueJobs, nil
}

type Alert struct {
	CompanyName      string
	ID               string
	FirstName        string
	LastName         string
	JobPostingURL    string
	ObjectKeyBase    string
	ResumeID         string
	ChatID           int64
	MatchLevel       sql.NullString
	MinimumMatch     string
	Role             string
	Category         string
	JobType          string
	SourceJobType    string
	PreferredJobType string
	Preferences      []string
	F1Mode           string
	F1Acceptance     string
}

func (t *TelegramHandler) pollAlerts(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := t.handleAlerts(ctx); err != nil {
				slog.ErrorContext(ctx, "error handling alerts", "error", err)
			}
		}
	}
}

func (t *TelegramHandler) handleAlerts(ctx context.Context) error {

	var alerts []*Alert

	// Recheck preferences at delivery. The PDF stays in R2 until the user downloads it.
	rows, err := t.db.QueryContext(
		ctx,
		`SELECT r.id, r.job_posting_url, t.id, t.object_key_base, s.chat_id, r.match_level, s.minimum_match,
		        COALESCE(NULLIF(TRIM(j.company_name), ''), r.company_name, ''),
		        COALESCE(NULLIF(TRIM(j.role), ''), j.title, ''), COALESCE(j.category, ''),
		        COALESCE(NULLIF(j.job_type, 'unknown'), j.source_job_type), j.source_job_type, s.job_type_preference,
		        s.preferences, s.f1_alert_mode, COALESCE(j.f1_acceptance, 'unknown')
		 FROM resume_generation_queue AS r
		 JOIN job_postings AS j ON j.id = r.job_posting_id
		 JOIN tailored_resumes AS t
			ON t.job_posting_id = r.job_posting_id
		  	AND t.subscriber_id = r.subscriber_id
		 JOIN subscribers AS s
			ON s.id = r.subscriber_id
		 WHERE s.is_telegram_enabled AND r.status = 'deliver' AND j.details_status = 'ready'
		 LIMIT 10
		`,
	)
	if err != nil {
		return err
	}

	defer rows.Close()

	for rows.Next() {
		var alert Alert

		err := rows.Scan(
			&alert.ID,
			&alert.JobPostingURL,
			&alert.ResumeID,
			&alert.ObjectKeyBase,
			&alert.ChatID,
			&alert.MatchLevel,
			&alert.MinimumMatch,
			&alert.CompanyName,
			&alert.Role,
			&alert.Category,
			&alert.JobType,
			&alert.SourceJobType, &alert.PreferredJobType,
			pq.Array(&alert.Preferences),
			&alert.F1Mode,
			&alert.F1Acceptance,
		)

		if err != nil {
			return err
		}

		alerts = append(alerts, &alert)
	}

	err = rows.Err()
	if err != nil {
		return err
	}

	// Finish this batch before another poll can pick up the same deliveries.
	var batch sync.WaitGroup
	for _, alert := range alerts {
		batch.Go(func() {
			metrics.AlertActiveWorkers.Inc()
			defer metrics.AlertActiveWorkers.Dec()

			err := t.handleAlert(ctx, alert)
			if err != nil {

				slog.ErrorContext(
					ctx,
					"alert error",
					slog.String("resume queue generation id", alert.ID),
					slog.Int64("chat id", alert.ChatID),
					slog.String("error", err.Error()),
				)
			}
		})
	}
	batch.Wait()

	return nil
}

func (a *Alert) caption() string {
	// Keep the notification headline on one line and escape HTML from the feed.
	field := func(value string) string {
		text := []rune(strings.Join(strings.Fields(value), " "))
		if len(text) > 150 {
			text = append(text[:149], '…')
		}
		return html.EscapeString(string(text))
	}
	company, role := field(a.CompanyName), field(a.Role)
	headline := company
	if company == "" {
		headline = role
	} else if role != "" {
		headline += " — " + role
	}

	lines := []string{"<b>" + headline + "</b>", ""}
	if category := field(a.Category); category != "" {
		lines = append(lines, "- Category: "+category)
	}
	switch a.JobType {
	case "internship":
		lines = append(lines, "- Job type: Internship")
	case "new_grad":
		lines = append(lines, "- Job type: New Grad")
	}
	lines = append(lines, "", a.matchLabel())
	caption := strings.Join(lines, "\n")
	if a.F1Mode != "all" && a.F1Acceptance == "accepted" {
		caption += "\n⭐ This posting welcomes F-1 applicants."
	}
	return caption
}

func (a *Alert) matchLabel() string {
	switch a.MatchLevel.String {
	case "Low match":
		return "🟥 Low Match"
	case "Fair match":
		return "🟧 Fair Match"
	case "Good match":
		return "🟨 Good Match"
	case "Strong match":
		return "🟩 Strong Match"
	default:
		return "Match unavailable"
	}
}

func (a *Alert) filename() string {
	name := strings.Join(strings.Fields(a.FirstName+" "+a.LastName), "_")
	if name == "" {
		return "Resume.pdf"
	}
	name = strings.NewReplacer("/", "-", "\\", "-", "\"", "'").Replace(name)
	for len(name) > 210 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name + "_Resume.pdf"
}

func (a *Alert) meetsMinimumMatch() bool {
	return a.MatchLevel.Valid && llm.MeetsMinimumMatch(a.MatchLevel.String, a.MinimumMatch)
}

func (t *TelegramHandler) handleAlert(ctx context.Context, alert *Alert) error {

	// The subscriber may have changed their preference since the PDF was generated.
	if !alert.meetsMinimumMatch() || alert.JobType != alert.SourceJobType || alert.JobType != alert.PreferredJobType ||
		!slices.Contains(alert.Preferences, alert.Category) || (alert.F1Mode == "only" && alert.F1Acceptance != "accepted") {
		_, err := t.db.ExecContext(ctx, `
			UPDATE resume_generation_queue
			SET status = 'skipped'
			WHERE id = $1 AND status = 'deliver'
		`, alert.ID)
		return err
	}

	// Reuse the same link if sending the alert needs to be retried.
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A restart may have canceled this delivery after the polling query.
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT true FROM resume_generation_queue r
		JOIN subscribers s ON s.id=r.subscriber_id
		WHERE r.id=$1 AND r.status='deliver' AND s.is_telegram_enabled AND s.chat_id=$2
		FOR UPDATE OF r`, alert.ID, alert.ChatID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var token string
	err = tx.QueryRowContext(ctx, `
		UPDATE tailored_resumes SET download_token = COALESCE(download_token, $1)
		WHERE id = $2 RETURNING download_token
	`, rand.Text(), alert.ResumeID).Scan(&token)
	if err != nil {
		return err
	}

	baseURL := config.Cfg.TelegramWebhookURL
	message := tgbotapi.NewMessage(alert.ChatID, alert.caption())
	message.ParseMode = tgbotapi.ModeHTML
	message.DisableWebPagePreview = true
	message.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonURL("📄 Download Resume", baseURL+"/download/"+token),
			tgbotapi.NewInlineKeyboardButtonURL("📝 Open in Overleaf", baseURL+"/overleaf/"+alert.ObjectKeyBase),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonURL("🚀 Apply", alert.JobPostingURL),
		),
	)

	if _, err := t.bot.Send(message); err != nil {
		return err
	}

	if _, err = tx.ExecContext(ctx, "UPDATE resume_generation_queue SET status='done' WHERE id=$1", alert.ID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	metrics.ResumesDeliveredTotal.Inc()
	return nil
}
