package jobpostingdescriptionfetcher

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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
		CREATE TEMP TABLE job_postings (id text PRIMARY KEY, url text, formatted_description text, structured_description jsonb);
		CREATE TEMP TABLE job_description_fetch_queue (id serial, job_posting_id text, status text, created_at timestamp DEFAULT now(), attempts int DEFAULT 0, retry_at timestamptz DEFAULT now(), fulfilled_at timestamptz);
	`)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/blocked" {
			fmt.Fprint(w, "<h1>Access denied</h1>")
			return
		}
		fmt.Fprint(w, `<main><h2>Responsibilities</h2><p>Build and maintain services that power inventory updates across a network of stores. Work with designers, analysts and other engineers to plan changes and document the results. Review proposed changes with teammates and investigate production incidents.</p><ul><li>Write tests</li></ul></main>`)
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
		err = db.QueryRow(`SELECT formatted_description FROM job_postings j JOIN job_description_fetch_queue q ON j.id=q.job_posting_id
          WHERE j.id=$1 AND structured_description->'blocks'->2->>'kind'='bullet' AND q.status='processed' AND fulfilled_at IS NOT NULL`, id).Scan(&description)
		if err != nil || !strings.HasSuffix(description, "\n- Write tests") {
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

	_, err = db.Exec(`INSERT INTO job_postings(id,url) VALUES('blocked',$1)`, server.URL+"/blocked")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO job_description_fetch_queue(job_posting_id,status) VALUES('blocked','enqueued')`)
	if err != nil {
		t.Fatal(err)
	}
	poll()
	var retry bool
	err = db.QueryRow(`SELECT formatted_description IS NULL AND structured_description IS NULL
 AND status='enqueued' AND attempts=1 AND retry_at>now() FROM job_postings j JOIN job_description_fetch_queue q
 ON q.job_posting_id=j.id WHERE j.id='blocked'`).Scan(&retry)
	if err != nil || !retry {
		t.Fatalf("blocked page should be retried: %v", err)
	}

	for attempt := 2; attempt <= 3; attempt++ {
		if _, err := db.Exec("UPDATE job_description_fetch_queue SET retry_at=now() WHERE job_posting_id='blocked'"); err != nil {
			t.Fatal(err)
		}
		poll()
	}
	var failed bool
	err = db.QueryRow("SELECT status='failed' AND attempts=3 FROM job_description_fetch_queue WHERE job_posting_id='blocked'").Scan(&failed)
	if err != nil || !failed {
		t.Fatalf("expected terminal failure after three attempts: %v", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := j.Start(cancelled); !errors.Is(err, context.Canceled) || j.scraper != nil {
		t.Fatalf("browser shutdown failed: %v", err)
	}
}
