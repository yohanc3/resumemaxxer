package observer

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/lib/pq"
	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/metrics"
)

type Observer struct {
	interval time.Duration
	url      string
	jobType  string
	db       *sql.DB
	seen     map[string]bool
}

func NewObserver(interval time.Duration, url, jobType string, db *sql.DB) *Observer {
	return &Observer{interval: interval, url: url, jobType: jobType, db: db}
}

func (o *Observer) Watch(ctx context.Context) {

	ticker := time.NewTicker(o.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			if err := o.fetchAndUpdateListings(ctx); err != nil {
				slog.Log(ctx, slog.LevelError, "could not process listings", "feed", o.jobType,
					slog.String("error", err.Error()),
				)
			} else {
				slog.DebugContext(ctx, "successfully fetched and processed listings.")
			}
		}
	}

}

// Fetches new listings, and process them by pushing new listings into job queue
// and listings table. Not the best naming convention, naming things is hard.
func (o *Observer) fetchAndUpdateListings(ctx context.Context) error {

	listings, err := o.fetchListings(ctx)
	if err != nil {
		return err
	}

	// A listing can appear in the feed hours after its posting date. Check
	// recent IDs instead of moving a timestamp forward on every empty poll.
	pending, recent := o.recentListings(listings, time.Now())
	if len(pending) > 0 {
		if err := o.processListings(ctx, pending); err != nil {
			return err
		}
	}

	// Only remember IDs after the database write succeeds.
	o.seen = recent
	return nil
}

func (o *Observer) recentListings(listings []*jobposting.Listing, now time.Time) ([]*jobposting.Listing, map[string]bool) {
	cutoff := now.Add(-2 * time.Hour).Unix()
	recent := make(map[string]bool)
	var pending []*jobposting.Listing
	for _, listing := range listings {
		if !listing.Active || !listing.IsVisible || listing.DatePosted <= cutoff || recent[listing.ID] {
			continue
		}
		recent[listing.ID] = true
		if !o.seen[listing.ID] {
			switch listing.Category {
			case "Software Engineering":
				listing.Category = "Software"
			case "Data Science, AI & Machine Learning":
				listing.Category = "AI/ML/Data"
			case "Product Management":
				listing.Category = "Product"
			}
			pending = append(pending, listing)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		return pending[i].DatePosted > pending[j].DatePosted
	})
	return pending, recent
}

// Fetches all listings and returns them
func (o *Observer) fetchListings(ctx context.Context) ([]*jobposting.Listing, error) {
	url := o.url

	// create and execute request
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("error when constructing request with url: %v. error: %w", o.url, err)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error when fetching listings with url: %v. error: %w", o.url, err)
	}

	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch listings: %s", res.Status)
	}

	var listings []*jobposting.Listing
	if err := json.NewDecoder(res.Body).Decode(&listings); err != nil {
		return nil, fmt.Errorf("decode listings: %w", err)
	}

	return listings, nil
}

func (o *Observer) processListings(ctx context.Context, listings []*jobposting.Listing) error {
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Serialize just the writes from the two feeds. The same URL can have different IDs,
	// so both observers must not pass the URL check before either one commits.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext('observer.listings'))"); err != nil {
		return err
	}

	var discovered int64
	for _, listing := range listings {
		// Only a newly discovered posting creates queue rows. Restarting the observer
		// after a preference change must not replay listings from the last two hours.
		result, err := tx.ExecContext(ctx, `
			WITH added AS (
				INSERT INTO job_postings (
					id, source, category, company_name, title, active, terms, date_updated,
					date_posted, url, locations, company_url, is_visible, sponsorship, degrees, source_job_type
				)
				SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16
				WHERE NOT EXISTS (SELECT 1 FROM job_postings WHERE url = $10 AND url <> '')
				ON CONFLICT (id) DO NOTHING
				RETURNING id, url, company_name, category, source_job_type
			), queued AS (
				INSERT INTO resume_generation_queue (job_posting_id, job_posting_url, company_name, subscriber_id)
				SELECT j.id, j.url, j.company_name, s.id
				FROM added j JOIN subscribers s ON j.category = ANY(s.preferences)
					AND j.source_job_type = s.job_type_preference AND s.legacy_chat_id IS NULL
				FOR SHARE OF s
				ON CONFLICT (subscriber_id, job_posting_id) DO NOTHING
			)
			INSERT INTO job_description_fetch_queue (job_posting_id, status)
			SELECT id, 'enqueued' FROM added
		`, listing.ID, listing.Source, listing.Category, listing.CompanyName, listing.Title,
			listing.Active, pq.Array(listing.Terms), time.Unix(listing.DateUpdated, 0).UTC(),
			time.Unix(listing.DatePosted, 0).UTC(), listing.URL, pq.Array(listing.Locations),
			listing.CompanyURL, listing.IsVisible, listing.Sponsorship, pq.Array(listing.Degrees), o.jobType)
		if err != nil {
			return fmt.Errorf("insert listing %s: %w", listing.ID, err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		discovered += n
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	metrics.JobsDiscoveredTotal.Add(float64(discovered))
	slog.InfoContext(ctx, "observer batch processed", "feed", o.jobType, "new postings", discovered)
	return nil
}
