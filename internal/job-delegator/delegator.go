package jobdelegator

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/lib/pq"
	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/llm"
	"github.com/yohanc3/resumemaxxer/internal/metrics"
	resumehandler "github.com/yohanc3/resumemaxxer/internal/resume-handler"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

type JobDetailsClient interface {
	GetJobDetails(ctx context.Context, title, description string) (llm.JobDetails, error)
}

type jobDelegator struct {
	db            *sql.DB
	interval      time.Duration
	resumeBuilder *resumehandler.ResumeHandler
	detailsClient JobDetailsClient
	objectstorage objectstorage.ObjectStorage
	wg            sync.WaitGroup
	sem           chan struct{}
}

func NewJobDelegator(
	db *sql.DB,
	interval time.Duration,
	resumeBuilder *resumehandler.ResumeHandler,
	detailsClient JobDetailsClient,
	objectStorage objectstorage.ObjectStorage,
	SEMAPHORE_LENGTH int,
) *jobDelegator {
	return &jobDelegator{
		db:            db,
		interval:      interval,
		resumeBuilder: resumeBuilder,
		detailsClient: detailsClient,
		objectstorage: objectStorage,
		sem:           make(chan struct{}, SEMAPHORE_LENGTH),
	}
}

func (j *jobDelegator) Start(ctx context.Context) error {
	var pool sync.WaitGroup
	pool.Go(func() { j.runDetailsPool(ctx) })
	defer pool.Wait()

	ticker := time.NewTicker(j.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := j.DelegateJobs(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "error delegating resume jobs", "error", err)
			}
		}
	}
}

const detailsWorkerCount = 3

type detailsJob struct {
	id, title, description string
}

func (j *jobDelegator) runDetailsPool(ctx context.Context) {
	jobs := make(chan detailsJob, detailsWorkerCount)
	completed := make(chan string, detailsWorkerCount)
	var workers sync.WaitGroup
	for range detailsWorkerCount {
		workers.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				if err := j.fetchJobDetails(ctx, job); err != nil && ctx.Err() == nil {
					slog.ErrorContext(ctx, "error fetching job details", "error", err)
				}
				completed <- job.id
			}
		})
	}
	defer workers.Wait()
	defer close(jobs)

	// Only the poller tracks outstanding jobs, including calls that outlive their reservation.
	active := make([]string, 0, detailsWorkerCount)
	ticker := time.NewTicker(j.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-completed:
			i := slices.Index(active, id)
			active = slices.Delete(active, i, i+1)
		case <-ticker.C:
			if len(active) == detailsWorkerCount {
				continue
			}
			batch, err := j.claimDetailsJobs(ctx, active)
			if err != nil {
				slog.ErrorContext(ctx, "error claiming job details", "error", err)
				continue
			}
			for _, job := range batch {
				active = append(active, job.id)
				jobs <- job
			}
		}
	}
}

func (j *jobDelegator) claimDetailsJobs(ctx context.Context, active []string) ([]detailsJob, error) {
	// Reserve only enough postings for free workers. The row locks end before
	// any API calls, and a crashed process leaves jobs retryable after a minute.
	rows, err := j.db.QueryContext(ctx, `
		UPDATE job_postings
		SET details_retry_at = NOW() + INTERVAL '1 minute'
		WHERE id IN (
			SELECT id FROM job_postings
			WHERE details_status = 'pending' AND details_retry_at <= NOW()
			  AND formatted_description IS NOT NULL
			  AND NOT (id = ANY($1::uuid[]))
			ORDER BY date_posted DESC NULLS LAST, id
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, COALESCE(title, ''), formatted_description
	`, pq.Array(active), detailsWorkerCount-len(active))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []detailsJob
	for rows.Next() {
		var job detailsJob
		if err := rows.Scan(&job.id, &job.title, &job.description); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (j *jobDelegator) fetchJobDetails(ctx context.Context, job detailsJob) error {
	metrics.JobDetailsActiveWorkers.Inc()
	defer metrics.JobDetailsActiveWorkers.Dec()
	requestCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	details, err := j.detailsClient.GetJobDetails(requestCtx, job.title, job.description)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// Stop after three failed requests without spending any subscriber retries.
		_, saveErr := j.db.ExecContext(ctx, `
			UPDATE job_postings
			SET details_failures = details_failures + 1,
			    details_status = CASE WHEN details_failures + 1 >= 3 THEN 'failed' ELSE 'pending' END
			WHERE id = $1 AND details_status = 'pending'
		`, job.id)
		if saveErr != nil {
			return fmt.Errorf("record details failure for %s: %w", job.id, saveErr)
		}
		return fmt.Errorf("fetch details for %s: %w", job.id, err)
	}

	_, err = j.db.ExecContext(ctx, `
		UPDATE job_postings
		SET role = $2, job_type = $3, f1_acceptance = $4, requirements = $5, details_status = 'ready'
		WHERE id = $1 AND details_status = 'pending'
	`, job.id, details.Role, details.JobType, details.F1Acceptance, details.Requirements)
	if err != nil {
		return fmt.Errorf("save details for %s: %w", job.id, err)
	}
	return nil
}

func (j *jobDelegator) DelegateJobs(ctx context.Context) error {

	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		slog.Log(ctx, slog.LevelError, "error when starting transaction for delegating jobs")
		return fmt.Errorf("error when starting transaction for delegating jobs. error: %w", err)
	}

	defer tx.Rollback()

	// Read the saved score and current threshold together. Older postings have
	// no requirements summary, so screen them using the original description.
	rows, err := tx.QueryContext(ctx, `
			SELECT
				r.id, r.job_posting_id, j.formatted_description, 
				COALESCE(j.company_name, r.company_name), r.subscriber_id, r.retries, r.status,
				COALESCE(j.category, ''), s.preferences,
				s.f1_alert_mode, COALESCE(j.f1_acceptance, 'unknown'),
				j.source_job_type, COALESCE(NULLIF(j.job_type, 'unknown'), j.source_job_type), s.job_type_preference,
				COALESCE(NULLIF(j.requirements, ''), j.formatted_description),
				s.minimum_match, COALESCE(r.match_level, '')
			FROM resume_generation_queue AS r
			JOIN job_postings j ON j.id = r.job_posting_id
			JOIN subscribers s ON s.id = r.subscriber_id
			WHERE r.status = 'create_tailored_resume'
			  AND j.details_status = 'ready'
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
			&q.F1Mode,
			&q.F1Acceptance,
			&q.SourceJobType, &q.JobType, &q.PreferredJobType,
			&q.Requirements, &q.MinimumMatch, &q.MatchLevel,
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

		// Skip before allocating a worker or spending tokens on a tailored resume.
		if q.JobType != q.SourceJobType {
			slog.WarnContext(ctx, "job type disagrees with feed", "posting", q.JobPostingID, "feed", q.SourceJobType, "model", q.JobType)
		}

		if q.JobType != q.SourceJobType || q.JobType != q.PreferredJobType ||
			!slices.Contains(q.Preferences, q.Category) || (q.F1Mode == "only" && q.F1Acceptance != "accepted") {
			_, err := j.db.ExecContext(ctx, `
				UPDATE resume_generation_queue
				SET status = 'skipped'
				WHERE id = $1 AND status = 'create_tailored_resume'
			`, q.ID)
			if err != nil {
				slog.ErrorContext(ctx, "could not skip resume", "job_id", q.ID, "error", err)
			}
			continue
		}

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
		  AND j.details_status = 'ready' AND j.formatted_description IS NOT NULL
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

	// Low+ accepts every score, so keep the original single tailoring call.
	if q.MinimumMatch != "Low match" && q.MatchLevel == "" {
		if err := j.resumeBuilder.ScreenMatch(ctx, q); err != nil {
			return err
		}
	}

	if q.MatchLevel != "" && !llm.MeetsMinimumMatch(q.MatchLevel, q.MinimumMatch) {
		_, err := j.db.ExecContext(ctx, `
			UPDATE resume_generation_queue SET status = 'skipped'
			WHERE id = $1 AND status = 'create_tailored_resume'
		`, q.ID)
		return err
	}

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

	// Serialize finalization with alert toggles and resume replacements.
	err := j.db.QueryRowContext(ctx, `
		 WITH owner AS (
		   SELECT s.id,s.is_telegram_enabled FROM subscribers s
		   WHERE s.id=$2 FOR SHARE
		 )
		 UPDATE resume_generation_queue r
		 SET status=CASE WHEN owner.is_telegram_enabled THEN 'deliver' ELSE 'done' END
		 FROM owner WHERE r.id=$1 AND owner.id=r.subscriber_id AND r.status='create_tailored_resume'
		 RETURNING r.status`, q.ID, q.SubscriberID).Scan(&q.Status)
	if err == sql.ErrNoRows {
		return nil
	}
	return err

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
			WHERE id = $1 AND status='create_tailored_resume'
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
