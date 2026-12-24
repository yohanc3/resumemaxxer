package jobdelegator

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/lib/pq"
	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/metrics"
	resumecompiler "github.com/yohanc3/resumemaxxer/internal/resume-compiler"
	resumehandler "github.com/yohanc3/resumemaxxer/internal/resume-handler"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

type jobDelegator struct {
	db             *sql.DB
	interval       time.Duration
	resumeBuilder  *resumehandler.ResumeHandler
	resumeCompiler *resumecompiler.ResumeCompiler
	objectstorage  objectstorage.ObjectStorage
	wg             sync.WaitGroup
	sem            chan struct{}
}

func NewJobDelegator(
	db *sql.DB,
	interval time.Duration,
	resumeBuilder *resumehandler.ResumeHandler,
	resumeCompiler *resumecompiler.ResumeCompiler,
	objectStorage objectstorage.ObjectStorage,
	SEMAPHORE_LENGTH int,
) *jobDelegator {
	return &jobDelegator{
		db:            db,
		interval:      interval,
		resumeBuilder: resumeBuilder,
		objectstorage: objectStorage,
		sem:           make(chan struct{}, SEMAPHORE_LENGTH),
	}
}

func (j *jobDelegator) Start(ctx context.Context) error {

	ticker := time.NewTicker(j.interval)
	defer ticker.Stop()

	for {
		select {

		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := j.DelegateJobs(ctx); err != nil {
				slog.ErrorContext(
					ctx,
					"error when delegating jobs",
					slog.String("error", err.Error()),
				)
			}
		}
	}
}

func (j *jobDelegator) DelegateJobs(ctx context.Context) error {

	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		slog.Log(ctx, slog.LevelError, "error when starting transaction for delegating jobs")
		return fmt.Errorf("error when starting transaction for delegating jobs. error: %w", err)
	}

	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
			SELECT
				r.id, r.job_posting_id, j.formatted_description, 
				j.company_name, r.subscriber_id, r.retries, r.status, j.category, s.preferences
			FROM resume_generation_queue AS r
			JOIN job_postings j ON j.id = r.job_posting_id
			JOIN subscribers s ON s.id = r.subscriber_id
			WHERE 
				(r.status IN ('create_tailored_resume'))
				AND j.formatted_description IS NOT NULL
			ORDER BY r.created_at
			LIMIT 3
			FOR UPDATE OF r SKIP LOCKED
	`)

	if err != nil {
		return fmt.Errorf("error when getting jobs from resume_queue_jobs table. %w", err)
	}

	var queueJobs []*jobposting.QueueJob

	for rows.Next() {

		q := &jobposting.QueueJob{}

		err := rows.Scan(
			&q.ID,
			&q.JobPostingID,
			&q.JobPostingDescription,
			&q.CompanyName,
			&q.SubscriberID,
			&q.Retries,
			&q.Status,
			&q.Category,
			pq.Array(&q.Preferences),
		)

		if err != nil {
			slog.Log(
				ctx,
				slog.LevelError,
				fmt.Sprintf(
					"error when scanning job from resume_queue_jobs table. %v",
					err.Error(),
				),
			)
			continue
		}

		queueJobs = append(queueJobs, q)

	}

	if err = rows.Close(); err != nil {
		return err
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("errors when scanning rows. %w", err)
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	activeIDs := make([]string, 0, len(queueJobs))
	for _, q := range queueJobs {
		activeIDs = append(activeIDs, q.ID)

		// Trigger rcreation step
		j.sem <- struct{}{}
		j.wg.Add(1)

		go func(q *jobposting.QueueJob) {

			// Queue up task through our semaphore
			defer j.wg.Done()
			defer func() { <-j.sem }()

			metrics.ResumeActiveWorkers.Inc()
			defer metrics.ResumeActiveWorkers.Dec()

			if err := j.HandleJob(ctx, q); err != nil {
				slog.ErrorContext(ctx, "error when handling job", slog.String("error", err.Error()))
				j.OnJobError(ctx, q, err)
			}

		}(q)

	}

	j.updateQueueMetrics(ctx, activeIDs)
	j.wg.Wait()

	slog.DebugContext(ctx, fmt.Sprintf("successfully enqueued %v jobs", len(queueJobs)))
	return nil
}

func (j *jobDelegator) updateQueueMetrics(ctx context.Context, activeIDs []string) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	// Match the poller's eligibility rules but exclude the batch just dispatched.
	// MIN finds the oldest waiting row. Its age in seconds defaults to zero
	// when the queue is empty.
	var depth, age float64
	err := j.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(EXTRACT(EPOCH FROM NOW() - MIN(r.created_at)), 0)
		FROM resume_generation_queue AS r
		JOIN job_postings AS j ON j.id = r.job_posting_id
		WHERE r.status = 'create_tailored_resume'
		  AND j.formatted_description IS NOT NULL
		  AND NOT (r.id = ANY($1::uuid[]))
	`, pq.Array(activeIDs)).Scan(&depth, &age)
	if err != nil {
		slog.ErrorContext(ctx, "could not measure resume queue", "error", err)
		return
	}
	metrics.ResumeQueueDepth.Set(depth)
	metrics.OldestResumeJobAge.Set(age)
}

func (j *jobDelegator) HandleJob(ctx context.Context, q *jobposting.QueueJob) error {

	slog.InfoContext(
		ctx,
		"resume generation job claimed",
		slog.String("queue job id", q.ID),
		slog.String("job posting id", q.JobPostingID),
		slog.String("status", q.Status),
		slog.Int("retries", q.Retries),
	)

	start := time.Now()
	err := j.generateTailoredResume(ctx, q)
	metrics.ResumeGenerationDuration.Observe(time.Since(start).Seconds())

	if err != nil {
		metrics.ResumesGeneratedTotal.WithLabelValues("failure").Inc()
		return err
	}
	metrics.ResumesGeneratedTotal.WithLabelValues("success").Inc()

	if err = j.checkpoint(ctx, q); err != nil {
		return err
	}

	return nil
}

func (j *jobDelegator) generateTailoredResume(ctx context.Context, q *jobposting.QueueJob) error {
	resumeBytes, latex, err := j.resumeBuilder.CreateResume(ctx, q)
	if err != nil {
		return err
	}

	fileName := fmt.Sprintf(
		"%s_%s_%s",
		q.SubscriberID,
		q.ID,
		q.JobPostingID,
	)

	objectKey := fmt.Sprintf(
		"%s_%s_%s",
		q.SubscriberID,
		q.ID,
		q.JobPostingID,
	)

	_, err = j.db.ExecContext(
		ctx,
		`
		INSERT INTO tailored_resumes (
			job_posting_id, subscriber_id, object_key_base, filename, status
		)
		VALUES ($1, $2, $3, $4, 'pending')
      	ON CONFLICT (job_posting_id, subscriber_id) DO UPDATE
      	SET object_key_base = tailored_resumes.object_key_base
      	RETURNING object_key_base, status
		`,
		q.JobPostingID,
		q.SubscriberID,
		objectKey,
		fileName,
	)

	if err != nil {
		return err
	}

	if q.Status == "archived" {
		return nil
	}

	_, err = j.objectstorage.Put(ctx, resumeBytes, objectKey+".pdf", "application/pdf")
	if err != nil {
		return fmt.Errorf("error when putting tailored resume bytes in r2: %w", err)
	}

	_, err = j.objectstorage.Put(ctx, []byte(latex), objectKey+".tex", "text/x-tex")

	if err != nil {
		return fmt.Errorf("error when putting latex resume in r2: %w", err)
	}

	_, err = j.db.ExecContext(
		ctx,
		`UPDATE tailored_resumes SET status = 'archived'
		 WHERE tailored_resumes.subscriber_id = $1 
		 AND tailored_resumes.job_posting_id = $2
		`,
		q.SubscriberID,
		q.JobPostingID,
	)

	if err != nil {
		return err
	}

	return nil
}

func (j *jobDelegator) checkpoint(ctx context.Context, q *jobposting.QueueJob) error {

	q.Status = "deliver"

	_, err := j.db.ExecContext(
		ctx,
		"UPDATE resume_generation_queue SET status = $1 WHERE id = $2",
		q.Status,
		q.ID,
	)

	if err != nil {
		return err
	}

	return nil

}

func (j *jobDelegator) OnJobError(ctx context.Context, q *jobposting.QueueJob, jobError error) {
	// if job errored out >3 times, insert into dead letter queue and alert me
	// else, mark it as not_processed
	// if anything fails, just log the queue object and the error itself
	if q.Retries >= 3 {
		slog.Log(
			ctx,
			slog.LevelInfo,
			fmt.Sprintf(
				"queue job retried 3+ times (%v). inserting into dead letter queue: %s",
				q.Retries, q.ID,
			),
		)

		tx, err := j.db.BeginTx(ctx, nil)
		if err != nil {
			slog.ErrorContext(
				ctx,
				"error when starting transaction",
				slog.String("error", err.Error()),
			)
			return
		}

		defer tx.Rollback()

		_, err = tx.ExecContext(ctx, `
			INSERT INTO resume_queue_jobs_dlq(
				resume_queue_job_id, job_posting_id, failed_at, last_error
			)
			VALUES($1, $2, NOW(), $3);
		`,
			q.ID, q.JobPostingID, jobError.Error(),
		)
		if err != nil {
			slog.ErrorContext(ctx, "error when inserting into resume_queue_jobs_dlq.",
				slog.String("queue job: ", fmt.Sprintf("%+v", q)),
				slog.String("error", err.Error()),
			)
			return
		}

		_, err = tx.ExecContext(ctx, `
			UPDATE resume_generation_queue SET status = 'failed'
			WHERE id = $1
		`, q.ID)
		if err != nil {
			slog.ErrorContext(ctx, "error when setting resume queue job status to 'failed'.",
				slog.String("queue job: ", fmt.Sprintf("%+v", q)),
				slog.String("error", err.Error()),
			)
			return
		}

		err = tx.Commit()
		if err != nil {
			slog.ErrorContext(
				ctx,
				fmt.Sprintf("error when committing transaction %v", err.Error()),
				slog.String("queue job", fmt.Sprintf("%+v", q)),
			)
			return
		}

		metrics.DeadLetterJobsTotal.Inc()
	} else {
		slog.InfoContext(
			ctx,
			fmt.Sprintf("queue job retried %v times. retrying job...", q.Retries),
			slog.String("job id", q.ID),
			)

		// increment queue job retry counter
		result, err := j.db.ExecContext(ctx, `
				UPDATE resume_generation_queue
				SET retries = retries + 1
				WHERE id = $1
			`, q.ID)
		if err != nil {
			slog.ErrorContext(
				ctx,
				"error when re-queueing errored job",
				slog.String("err", err.Error()),
			)
			return
		}
		if rows, err := result.RowsAffected(); err == nil && rows > 0 {
			metrics.JobRetriesTotal.Inc()
		}
	}
}
