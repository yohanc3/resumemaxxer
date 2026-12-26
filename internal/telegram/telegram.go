package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/lib/pq"
	"github.com/yohanc3/resumemaxxer/internal/config"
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
}

type SignupQueueJob struct {
	id					string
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
		SIGNUP_WORKER_LENGTH:   SIGNUP_WORKER_LENGTH,
	}
}

func (t *TelegramHandler) Run(ctx context.Context, updatesChannel tgbotapi.UpdatesChannel) error {

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	workerChan := make(chan error, 1)

	go func() {
		if err := t.startWorkers(ctx, t.SIGNUP_WORKER_LENGTH); err != nil {
			workerChan <- err
		}
	}()

	ticker := time.NewTicker(time.Second * 5)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case update, ok := <-updatesChannel:
			if !ok {
				return fmt.Errorf("updates channel closed")
			}

			switch {

			// handle case where user is choosing job alert categories preferences
			case update.CallbackQuery != nil:
				go func() {
					err := t.handleUserPreferencesCallback(ctx, update.CallbackQuery)
					if err != nil {
						slog.ErrorContext(
							ctx,
							"error when handling user preferences callback",
							slog.String("error", err.Error()),
						)
					}
				}()

			// handle case where user is starting signup process
			case update.Message != nil:
				go func() {
					err := t.enqueueSignup(ctx, update)
					if err != nil {
						slog.ErrorContext(
							ctx,
							"error when signing user up",
							slog.String("error", err.Error()),
						)
					}
				}()

			}

		case <-ticker.C:
			go func() {
				err := t.handleAlerts(ctx)
				if err != nil {
					slog.ErrorContext(
						ctx,
						"error when handling alerts",
						slog.String("error", err.Error()),
					)
				}
			}()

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
		FROM subscription_queue
		WHERE status IN ('archive', 'parse_resume_text', 'send_preferences_request', 'notify_user')
		  AND NOT (id = ANY(COALESCE($1::uuid[], '{}'::uuid[])))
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

	if strings.Contains(update.Message.Text, "/start") {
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

		slog.ErrorContext(
			ctx,
			"error when sending message: 'message type not supported': %w",
			slog.String("message", fmt.Sprintf("%+v", update)),
		)

		return nil
	}

	chatID := update.Message.Chat.ID
	fileURL, err := t.bot.GetFileDirectURL(update.Message.Document.FileID)
	if err != nil {
		return fmt.Errorf(
			"error when getting direct file url when enqueing update: %w",
			err,
		)
	}

	subscriberID := uuid.New()
	// we want to ignore any request to move 'awaiting_preferences' since this step
	// can be ignored by the user, thus letting the worker unnecessarily wait on its status
	// moving forward

	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(
		ctx,
		"INSERT INTO subscribers (id, chat_id) VALUES ($1, $2)",
		subscriberID,
		chatID,
	)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(
		ctx,
		"INSERT INTO subscription_queue (subscriber_id, telegram_document_url) VALUES ($1, $2)",
		subscriberID,
		fileURL,
	)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(
		ctx,
		"INSERT INTO parsed_resumes (subscriber_id, parsed_resume) VALUES ($1, NULL)",
		subscriberID,
	)
	if err != nil {
		return err
	}

	if err = tx.Commit(); err != nil {
		return err
	}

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
			SELECT q.id, q.subscriber_id, q.status, q.telegram_document_url, 
				   s.chat_id, COALESCE(r.object_key, ''), COALESCE(r.filename, '')
			FROM subscription_queue as q 
			LEFT JOIN resumes AS r ON r.subscriber_id = q.subscriber_id
			JOIN subscribers AS s ON s.id = q.subscriber_id
				WHERE q.status IN ('archive', 'parse_resume_text','send_preferences_request', 'notify_user')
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

func (t *TelegramHandler) handleSignup(ctx context.Context, s *SignupQueueJob) error {

	for {
		var err error

		switch s.status {

		// Possible statuses are: archive, parse_resume_text, notify_user,
		//
		// fyi: each function is responsible for its own cleanup in case of a failure
		case "archive":
			err = t.archiveResume(ctx, s)

		case "parse_resume_text":
			err = t.parseResume(ctx, s)

		case "send_preferences_request":
			err = t.sendUserPreferencesMessage(ctx, s)

		// awaiting_preferences is never hit, because the worker omits these type of signup queue jobs
		// we want to explicitly ignore them, regardless.
		case "awaiting_preferences":
			return nil

		case "notify_user":
			err = t.notifyUser(ctx, s)

		case "finished":
			slog.InfoContext(
				ctx,
				"successfully signed up a new user",
				slog.String("subscriberID", s.subscriberID),
			)
			return nil

		default:
			return fmt.Errorf("unknown step: %s", s.status)
		}

		if err != nil {
			return fmt.Errorf("error when completing signup: %w", err)
		}

		// Persists outputs and the next step atomically.
		// If this fails, we don't execute the next step.
		if err := t.checkpoint(ctx, s); err != nil {
			return err
		}

	}

}

func (t *TelegramHandler) archiveResume(ctx context.Context, s *SignupQueueJob) error {

	if s.filename == "" && s.objectKey == "" {
		s.filename, s.objectKey = objectstorage.CreateFileMetadata(s.subscriberID)
	}

	_, err := t.db.ExecContext(
		ctx,
		"INSERT INTO resumes (subscriber_id, object_key, filename, status) VALUES ($1, $2, $3, 'pending')",
		s.subscriberID,
		s.objectKey,
		s.filename,
	)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.telegramDocumentURL, nil)
	if err != nil {
		slog.Error("error when forming telegram document request to archive it", slog.String("error", err.Error()))
		return fmt.Errorf("error when forming telegram document request to archive it")
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Error("error when downloading user document to archive it", slog.String("error", err.Error()))
		return fmt.Errorf("error when downloading user document to archive it")
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return errors.New("document download status isn't OK")
	}
	defer resp.Body.Close()

	bytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("error when reading file bytes: %w", err)
	}

	_, err = t.objectStorage.Put(ctx, bytes, s.objectKey, "application/pdf")
	if err != nil {
		return fmt.Errorf("error when storing resume")
	}

	_, err = t.db.ExecContext(
		ctx,
		"UPDATE resumes SET status = 'archived' WHERE subscriber_id = $1",
		s.subscriberID,
	)
	if err != nil {
		return err
	}

	_, err = t.db.ExecContext(
		ctx,
		"UPDATE subscription_queue SET status = 'parse_resume_text' WHERE subscriber_id = $1",
		s.subscriberID,
	)
	if err != nil {
		return err
	}

	slog.InfoContext(
		ctx,
		"successfully archived user's resume",
		slog.String("subscriber_id", s.subscriberID),
		slog.String("object key", s.objectKey),
	)

	return nil

}

func (t *TelegramHandler) parseResume(ctx context.Context, s *SignupQueueJob) error {

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.telegramDocumentURL, nil)
	if err != nil {
		slog.Error("error when forming telegram document request", slog.String("error", err.Error()))
		return fmt.Errorf("error when forming telegram document request")
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Error("error when downloading user document", slog.String("error", err.Error()))
		return fmt.Errorf("error when downloading user document")
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return errors.New("document download status isn't OK")
	}
	defer resp.Body.Close()

	bytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("error when reading file bytes: %w", err)
	}

	parsedResume, err := t.resumeHandler.ParseResume(ctx, bytes)
	if err != nil {
		return fmt.Errorf("parsing resume went wrong: %w", err)
	}

	parsedResumeJSONB, err := json.Marshal(parsedResume)
	if err != nil {
		return err
	}

	_, err = t.db.ExecContext(
		ctx,
		"UPDATE parsed_resumes SET parsed_resume = $1 WHERE subscriber_id = $2",
		parsedResumeJSONB,
		s.subscriberID,
	)
	if err != nil {
		return err
	}

	slog.InfoContext(
		ctx,
		"successfully parsed user's resume",
		slog.String("subscriber_id", s.subscriberID),
	)

	return nil
}

func (t *TelegramHandler) sendUserPreferencesMessage(ctx context.Context, s *SignupQueueJob) error {
	var preferencesJSON []byte

	err := t.db.QueryRowContext(ctx, `
		SELECT to_json(preferences) FROM subscribers WHERE id = $1
	`, s.subscriberID).Scan(&preferencesJSON)

	if err != nil {
		return err
	}

	var preferences []string
	if err := json.Unmarshal(preferencesJSON, &preferences); err != nil {
		return err
	}

	var buttons []tgbotapi.InlineKeyboardButton
	for _, category := range []string{"Software", "AI/ML/Data", "Product", "Hardware", "Quant"} {
		mark := "❌"
		if slices.Contains(preferences, category) {
			mark = "✅"
		}

		buttons = append(
			buttons,
			tgbotapi.NewInlineKeyboardButtonData(mark+" "+category, s.subscriberID+":"+category),
		)
	}

	message := tgbotapi.NewMessage(
		s.chatID,
		"What jobs are you interested in? You can select multiple categories.",
	)
	message.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(buttons[:3]...),
		tgbotapi.NewInlineKeyboardRow(buttons[3:]...),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❌ Submit", s.subscriberID+":Submit"),
		),
	)
	_, err = t.bot.Send(message)
	if err != nil {
		return err
	}

	_, err = t.db.ExecContext(ctx, `
		UPDATE subscription_queue
		SET claim_token = NULL, claim_until = NULL
		WHERE subscriber_id = $1
		`, s.subscriberID,
	)

	return err
}

func (t *TelegramHandler) handleUserPreferencesCallback(
	ctx context.Context,
	cb *tgbotapi.CallbackQuery,
) (err error) {
	if cb == nil || cb.Message == nil || cb.Message.Chat == nil {
		return nil
	}

	subscriberID, preference, ok := strings.Cut(cb.Data, ":")
	if !ok {
		return fmt.Errorf(
			"error when cutting callback data (expected subscriberID:preference) got: %q", cb.Data,
		)
	}

	if preference == "Submit" {

		_, err = t.bot.Request(tgbotapi.NewCallback(cb.ID, ""))
		if err != nil {
			return err
		}

		_, err = t.bot.Request(tgbotapi.NewDeleteMessage(cb.Message.Chat.ID, cb.Message.MessageID))
		if err != nil {
			return err
		}

		_, err = t.db.ExecContext(ctx, `
		  UPDATE subscription_queue
		  SET status = 'notify_user', queued_at = NOW()
		  WHERE subscriber_id = $1
			AND status = 'awaiting_preferences'
  	    `, subscriberID)

		if err != nil {
			return err
		}

		return nil
	}

	row := t.db.QueryRowContext(ctx, `
		UPDATE subscribers
		SET preferences =  CASE
		WHEN $1 = ANY(preferences) THEN array_remove(preferences, $1)
		ELSE array_append(preferences, $1)
		END
		WHERE id = $2
		RETURNING subscribers.preferences
		`,
		preference, subscriberID,
	)

	var updatedPreferences []string

	err = row.Scan(pq.Array(&updatedPreferences))
	if err != nil {
		return err
	}

	if err = row.Err(); err != nil {
		return err
	}

	_, err = t.bot.Request(tgbotapi.NewCallback(cb.ID, ""))
	if err != nil {
		return err
	}

	var buttons []tgbotapi.InlineKeyboardButton
	for _, category := range []string{"Software", "AI/ML/Data", "Product", "Hardware", "Quant"} {
		mark := "❌"
		if slices.Contains(updatedPreferences, category) {
			mark = "✅"
		}
		buttons = append(
			buttons,
			tgbotapi.NewInlineKeyboardButtonData(mark+" "+category, subscriberID+":"+category),
		)
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(buttons[:3]...),
		tgbotapi.NewInlineKeyboardRow(buttons[3:]...),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❌ Submit", subscriberID+":Submit"),
		),
	)

	_, err = t.bot.Request(tgbotapi.NewEditMessageReplyMarkup(
		cb.Message.Chat.ID,
		cb.Message.MessageID,
		keyboard,
	))

	if err != nil {
		return err
	}

	return nil
}

func (t *TelegramHandler) notifyUser(ctx context.Context, s *SignupQueueJob) error {

	_, err := t.bot.Send(
		tgbotapi.NewMessage(
			s.chatID,
			"You've been successfully signed up for new internship postings!",
		),
	)
	if err != nil {
		return err
	}

	slog.InfoContext(
		ctx,
		"successfully sent subscription notification to user",
		slog.String("subscriber_id", s.subscriberID),
	)
	return nil
}

func (t *TelegramHandler) checkpoint(ctx context.Context, s *SignupQueueJob) error {

	switch s.status {

	case "archive":
		s.status = "parse_resume_text"

	case "parse_resume_text":
		s.status = "send_preferences_request"

	case "send_preferences_request":
		s.status = "awaiting_preferences"

	case "awaiting_preferences":
		s.status = "notify_user"

	case "notify_user":
		s.status = "finished"

	case "finished":
		slog.InfoContext(ctx, "successfully signed up user", slog.String("userid", s.subscriberID))
		return nil

	}

	_, err := t.db.ExecContext(
		ctx,
		`UPDATE subscription_queue 
			SET status = $1 WHERE subscriber_id = $2
		`,
		s.status,
		s.subscriberID,
	)
	if err != nil {
		return err
	}

	return nil
}

type Alert struct {
	ID            string
	CompanyName   string
	JobPostingURL string
	ObjectKeyBase string
	SubscriberID  string
	ChatID        string
	MatchLevel    sql.NullString
	Role          string
	Category      string
	JobType       string
}

func (t *TelegramHandler) handleAlerts(ctx context.Context) error {

	var alerts []*Alert

	rows, err := t.db.QueryContext(
		ctx,
		`SELECT r.id, r.company_name, r.job_posting_url, r.subscriber_id, t.object_key_base, s.chat_id, r.match_level,
		        COALESCE(NULLIF(TRIM(j.role), ''), j.title, ''), COALESCE(j.category, ''), COALESCE(j.job_type, '')
		 FROM resume_generation_queue AS r
		 JOIN job_postings AS j ON j.id = r.job_posting_id
		 JOIN tailored_resumes AS t 
			ON t.job_posting_id = r.job_posting_id 
		  	AND t.subscriber_id = r.subscriber_id
		 JOIN subscribers AS s
			ON s.id = r.subscriber_id
		 WHERE r.status = 'deliver' AND j.details_status = 'ready'
		 LIMIT 10
		`,
	)
	if err != nil {
		return err
	}

	for rows.Next() {
		var alert Alert

		err := rows.Scan(
			&alert.ID,
			&alert.CompanyName,
			&alert.JobPostingURL,
			&alert.SubscriberID,
			&alert.ObjectKeyBase,
			&alert.ChatID,
			&alert.MatchLevel,
			&alert.Role,
			&alert.Category,
			&alert.JobType,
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

	defer rows.Close()

	for _, alert := range alerts {
		go func() {
			metrics.AlertActiveWorkers.Inc()
			defer metrics.AlertActiveWorkers.Dec()

			err := t.handleAlert(ctx, alert)
			if err != nil {

				slog.ErrorContext(
					ctx,
					"alert error",
					slog.String("resume queue generation id", alert.ID),
					slog.String("chat id", alert.ChatID),
					slog.String("error", err.Error()),
				)
			}
		}()
	}

	return nil
}

func (a *Alert) caption() string {
	// Keep the caption within Telegram's limit even for long, multiline feed values.
	field := func(value string) string {
		text := []rune(strings.Join(strings.Fields(value), " "))
		if len(text) > 150 {
			return string(text[:149]) + "…"
		}
		return string(text)
	}
	headline := "New job dropped at " + field(a.CompanyName)
	if role := field(a.Role); role != "" {
		headline += " for the role " + role
	}

	match := "Match unavailable"
	if a.MatchLevel.Valid {
		match = a.MatchLevel.String
	}
	details := []string{match}
	if category := field(a.Category); category != "" {
		details = append(details, category)
	}
	switch a.JobType {
	case "internship":
		details = append(details, "Internship")
	case "new_grad":
		details = append(details, "New grad")
	}
	return headline + "\n" + strings.Join(details, " · ")
}

func (t *TelegramHandler) handleAlert(ctx context.Context, alert *Alert) error {

	objectKey := fmt.Sprintf("%s.pdf", alert.ObjectKeyBase)

	resumeFilePDFBytes, err := t.objectStorage.Get(ctx, objectKey)
	if err != nil {
		return err
	}

	chatID, err := strconv.Atoi(alert.ChatID)
	if err != nil {
		return err
	}

	doc := tgbotapi.NewDocument(int64(chatID), tgbotapi.FileBytes{
		Name:  "Tailored_Resume_" + alert.CompanyName + ".pdf",
		Bytes: resumeFilePDFBytes,
	})
	doc.Caption = alert.caption()
	doc.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonURL("Apply", alert.JobPostingURL),
			tgbotapi.NewInlineKeyboardButtonURL(
				"Open in Overleaf",
				config.Cfg.TelegramWebhookURL+"/overleaf/"+alert.ObjectKeyBase,
			),
		),
	)

	_, err = t.bot.Send(doc)
	if err != nil {
		return err
	}

	metrics.ResumesDeliveredTotal.Inc()

	err = t.markAlertDone(ctx, alert)
	if err != nil {
		return err
	}

	return nil
}

func (t *TelegramHandler) markAlertDone(ctx context.Context, alert *Alert) error {
	_, err := t.db.ExecContext(
		ctx,
		"UPDATE resume_generation_queue SET status = 'done' WHERE id = $1",
		alert.ID,
	)
	if err != nil {
		return err
	}

	return nil
}
