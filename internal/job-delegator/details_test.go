package jobdelegator

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/yohanc3/resumemaxxer/internal/llm"
)

type detailsStub struct {
	calls int
	err   error
}

func (s *detailsStub) GetJobDetails(context.Context, string, string) (llm.JobDetails, error) {
	s.calls++
	return llm.JobDetails{Role: "Developer", JobType: "internship", F1Acceptance: "unknown"}, s.err
}

func detailsDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("DELEGATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("set DELEGATOR_TEST_DSN to a migrated test database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	// Keep all work on a temporary table in one PostgreSQL session.
	if _, err := db.Exec(`CREATE TEMP TABLE job_postings (LIKE public.job_postings INCLUDING ALL);
		SET search_path TO pg_temp`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestDetailsWorker(t *testing.T) {
	db := detailsDB(t)
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO job_postings (id, title, formatted_description)
	      VALUES (gen_random_uuid(), 'Intern', 'Build APIs'), (gen_random_uuid(), 'Waiting', NULL)`)

	model := &detailsStub{}
	j := jobDelegator{db: db, detailsClient: model}
	poll := func() error {
		t.Helper()
		jobs, err := j.claimDetailsJobs(t.Context(), []string{})
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) == 0 {
			return nil
		}
		return j.fetchJobDetails(t.Context(), jobs[0])
	}
	if err := poll(); err != nil {
		t.Fatal(err)
	}
	poll()
	var status, role, acceptance string
	err := db.QueryRow("SELECT details_status, role, f1_acceptance FROM job_postings WHERE title='Intern'").Scan(&status, &role, &acceptance)
	if err != nil || status != "ready" || role != "Developer" || acceptance != "unknown" || model.calls != 1 {
		t.Fatalf("unexpected result %q %q %q after %d calls: %v", status, role, acceptance, model.calls, err)
	}

	model.err = errors.New("provider down")
	exec("UPDATE job_postings SET formatted_description='A real description' WHERE title='Waiting'")
	for i := 0; i < 3; i++ {
		if err := poll(); err == nil {
			t.Fatal("expected model error")
		}
		poll() // The next tick must respect the reservation.
		exec("UPDATE job_postings SET details_retry_at=NOW() WHERE title='Waiting'")
	}
	poll()
	err = db.QueryRow("SELECT details_status FROM job_postings WHERE title='Waiting'").Scan(&status)
	if err != nil || status != "failed" || model.calls != 4 {
		t.Fatalf("got %q after %d calls: %v", status, model.calls, err)
	}
}

type blockingDetailsClient struct {
	started chan string
	release chan struct{}
}

func (c *blockingDetailsClient) GetJobDetails(ctx context.Context, title, description string) (llm.JobDetails, error) {
	c.started <- title
	select {
	case <-ctx.Done():
		return llm.JobDetails{}, ctx.Err()
	case <-c.release:
		return llm.JobDetails{Role: title, JobType: "unknown", F1Acceptance: "unknown"}, nil
	}
}

func TestDetailsPool(t *testing.T) {
	db := detailsDB(t)
	_, err := db.Exec(`INSERT INTO job_postings (id, title, formatted_description, date_posted)
		SELECT gen_random_uuid(), n::text, 'Build APIs', NOW() - n * INTERVAL '1 day'
		FROM generate_series(1, 4) n`)
	if err != nil {
		t.Fatal(err)
	}
	model := &blockingDetailsClient{started: make(chan string, 4), release: make(chan struct{}, 1)}
	j := jobDelegator{db: db, interval: 10 * time.Millisecond, detailsClient: model}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		j.runDetailsPool(ctx)
		close(done)
	}()
	next := func() string {
		t.Helper()
		select {
		case title := <-model.started:
			return title
		case <-ctx.Done():
			t.Fatal("timed out waiting for a worker")
			return ""
		}
	}
	seen := make(map[string]bool)
	for range 3 {
		seen[next()] = true
	}
	if !seen["1"] || !seen["2"] || !seen["3"] {
		t.Fatalf("unexpected initial jobs: %v", seen)
	}
	// Simulate overdue requests. The poller must still exclude the busy IDs.
	if _, err := db.Exec("UPDATE job_postings SET details_retry_at = NOW()"); err != nil {
		t.Fatal(err)
	}
	select {
	case title := <-model.started:
		t.Fatalf("started %s while three workers were busy", title)
	case <-time.After(50 * time.Millisecond):
	}
	model.release <- struct{}{}
	if got := next(); got != "4" {
		t.Fatalf("expected fourth job, got %s", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pool did not stop")
	}
}
