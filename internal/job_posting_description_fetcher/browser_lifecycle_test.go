package jobpostingdescriptionfetcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func TestBrowserLifecycle(t *testing.T) {
	dsn, chrome := os.Getenv("FETCHER_TEST_DSN"), os.Getenv("CHROME_BIN")
	if dsn == "" || chrome == "" {
		t.Skip("set FETCHER_TEST_DSN and CHROME_BIN to run the browser integration test")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Keep both temporary tables on the same PostgreSQL connection.
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TEMP TABLE job_postings (id text PRIMARY KEY, url text, formatted_description text);
		CREATE TEMP TABLE job_description_fetch_queue (id serial, job_posting_id text, status text, created_at timestamp DEFAULT now());
	`)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<p>Software engineer</p>")
	}))
	defer server.Close()

	j := NewJobDescriptionFetcher(db, 2)
	defer j.closeScraper()
	ctx := context.Background()
	poll := func() {
		t.Helper()
		if err := j.processMissingJobDescriptions(ctx); err != nil {
			t.Fatal(err)
		}
		j.wg.Wait()
	}
	poll()
	if j.scraper != nil {
		t.Fatal("empty queue launched Chromium")
	}

	for _, id := range []string{"first", "second"} {
		_, err := db.Exec(`WITH job AS (
			INSERT INTO job_postings (id, url) VALUES ($1, $2) RETURNING id
		) INSERT INTO job_description_fetch_queue (job_posting_id, status) SELECT id, 'enqueued' FROM job`, id, server.URL)
		if err != nil {
			t.Fatal(err)
		}
		if id == "first" {
			t.Setenv("CHROME_BIN", "/missing/chromium")
			if err := j.processMissingJobDescriptions(ctx); err == nil {
				t.Fatal("expected browser launch failure")
			}
			t.Setenv("CHROME_BIN", chrome)
		}
		poll()
		var description string
		err = db.QueryRow("SELECT trim(formatted_description) FROM job_postings WHERE id = $1", id).Scan(&description)
		if err != nil || NormalizeText(description) != "Software engineer" {
			t.Fatalf("job %s: got %q, error %v", id, description, err)
		}
		if id == "first" {
			j.lastUsed = time.Now().Add(-55 * time.Second)
			poll()
			if j.scraper == nil {
				t.Fatal("browser closed before one idle minute")
			}
			j.lastUsed = time.Now().Add(-time.Minute)
			poll()
			if j.scraper != nil {
				t.Fatal("idle browser still open")
			}
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := j.Start(cancelled); !errors.Is(err, context.Canceled) || j.scraper != nil {
		t.Fatalf("browser shutdown failed: %v", err)
	}
}
