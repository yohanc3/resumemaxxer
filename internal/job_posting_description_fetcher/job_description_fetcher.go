package jobpostingdescriptionfetcher

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/yohanc3/resumemaxxer/internal/metrics"
)

type JobDescriptionFetcher struct {
	db       *sql.DB
	sem      chan struct{}
	wg       sync.WaitGroup
	scraper  *Scraper
	lastUsed time.Time
}

type MissingJobDescriptionURL struct {
	url            string
	job_posting_id string
}

func NewJobDescriptionFetcher(db *sql.DB, workers int) *JobDescriptionFetcher {
	return &JobDescriptionFetcher{db: db, sem: make(chan struct{}, workers)}
}

func (j *JobDescriptionFetcher) closeScraper() {
	j.wg.Wait()
	if j.scraper != nil {
		if err := j.scraper.Close(); err != nil {
			slog.Error("error closing browser", "error", err)
		}
		j.scraper = nil
	}
}

func (j *JobDescriptionFetcher) Start(ctx context.Context) error {
	defer j.closeScraper()

	ticker := time.NewTicker(time.Second * 5)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:

			if err := j.processMissingJobDescriptions(ctx); err != nil {
				slog.ErrorContext(ctx, "error when processing missing job descriptions", slog.String("error", err.Error()))
			}

		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (j *JobDescriptionFetcher) processMissingJobDescriptions(ctx context.Context) error {

	if j.scraper == nil {
		// Check for work before claiming rows so a failed launch leaves jobs enqueued.
		var pending bool
		err := j.db.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM job_description_fetch_queue WHERE status = 'enqueued' AND retry_at <= now()
		)`).Scan(&pending)
		if err != nil || !pending {
			return err
		}

		j.scraper, err = NewScraper()
		if err != nil {
			return err
		}
		j.lastUsed = time.Now()
	}

	missingJobDescriptions, err := j.getMissingJobDescriptionsURLs(ctx)
	if err != nil {
		return err
	}

	if len(missingJobDescriptions) == 0 && len(j.sem) == 0 {
		if time.Since(j.lastUsed) >= time.Minute {
			j.closeScraper()
		}
		return nil
	}
	j.lastUsed = time.Now()

	for _, job := range missingJobDescriptions {
		j.sem <- struct{}{}
		j.wg.Add(1)

		go func(job *MissingJobDescriptionURL) {
			defer j.wg.Done()
			defer func() { <-j.sem }()

			metrics.ScraperActiveWorkers.Inc()
			defer metrics.ScraperActiveWorkers.Dec()

			start := time.Now()
			description, err := j.scraper.Description(ctx, job.url)
			metrics.ScraperDuration.Observe(time.Since(start).Seconds())
			if err == nil {
				err = j.saveJobDescription(ctx, description, job)
			}
			if err != nil {
				slog.WarnContext(ctx, "job description unavailable", "job", job.job_posting_id, "error", err)
				if err := j.retryDescription(ctx, job.job_posting_id); err != nil {
					slog.ErrorContext(ctx, "reschedule description", "error", err)
				}
			}
		}(job)
	}
	return nil
}

// An empty string passes the delegator's IS NOT NULL check. Leave the posting
// untouched and retry after five and ten minutes before marking it failed.
func (j *JobDescriptionFetcher) retryDescription(ctx context.Context, id string) error {
	_, err := j.db.ExecContext(ctx, `
		UPDATE job_description_fetch_queue
		SET status = CASE WHEN attempts >= 3 THEN 'failed' ELSE 'enqueued' END,
		    retry_at = now() + attempts * interval '5 minutes'
		WHERE job_posting_id = $1 AND status = 'processing'`, id)
	return err
}

func (j *JobDescriptionFetcher) saveJobDescription(ctx context.Context, d Description, job *MissingJobDescriptionURL) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	// Commit both representations and finish the queue entry in one statement.
	_, err = j.db.ExecContext(ctx, `
		WITH saved AS (
			UPDATE job_postings SET formatted_description = $1, structured_description = $2::jsonb
			WHERE id = $3 RETURNING id
		)
		UPDATE job_description_fetch_queue q SET status = 'processed', fulfilled_at = now()
		FROM saved WHERE q.job_posting_id = saved.id`, d.Text(), string(data), job.job_posting_id)
	return err
}

func (j *JobDescriptionFetcher) getMissingJobDescriptionsURLs(ctx context.Context) ([]*MissingJobDescriptionURL, error) {

	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("error when beginning tx before fetching job descriptions")
	}

	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
			WITH descriptions_jobs AS (
				SELECT j.url, q.id AS queue_id, q.job_posting_id
				FROM job_description_fetch_queue AS q
				JOIN job_postings AS j ON j.id = q.job_posting_id
				WHERE q.status = 'enqueued' AND q.retry_at <= now()
				ORDER BY q.created_at
				LIMIT $1
				FOR UPDATE OF q SKIP LOCKED
			)
			UPDATE job_description_fetch_queue AS q
			SET status = 'processing', attempts = attempts + 1
			FROM descriptions_jobs AS d
			WHERE q.id = d.queue_id
			RETURNING d.url, d.job_posting_id
		`, cap(j.sem))

	if err != nil {
		return nil, fmt.Errorf("error when fetching job description queue jobs. %w", err)
	}

	var missingJobDescriptions []*MissingJobDescriptionURL

	for rows.Next() {

		missingJobDescription := &MissingJobDescriptionURL{}

		if err := rows.Scan(&missingJobDescription.url, &missingJobDescription.job_posting_id); err != nil {
			return nil, fmt.Errorf("error when parsing row: %w", err)
		}

		missingJobDescriptions = append(missingJobDescriptions, missingJobDescription)

	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error caught after scanning all rows: %w", err)
	}

	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close queue rows: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit queue jobs: %w", err)
	}

	return missingJobDescriptions, nil
}
