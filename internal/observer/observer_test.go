package observer

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
)

func TestLateListingsAfterIdlePoll(t *testing.T) {
	now := time.Now()
	observer := NewObserver(time.Second, "", "internship", nil)
	first := &jobposting.Listing{Active: true, IsVisible: true, ID: "first", DatePosted: now.Unix()}
	feed := []*jobposting.Listing{first}
	pending, recent := observer.recentListings(feed, now)
	if len(pending) != 1 {
		t.Fatal("expected the initial listing")
	}
	observer.seen = recent
	pending, observer.seen = observer.recentListings(feed, now.Add(time.Minute))
	if len(pending) != 0 {
		t.Fatal("repeated poll returned an existing listing")
	}

	late := &jobposting.Listing{Active: true, IsVisible: true, ID: "late", DatePosted: now.Add(-time.Hour).Unix()}
	tied := &jobposting.Listing{Active: true, IsVisible: true, ID: "tied", DatePosted: first.DatePosted}
	pollTime := now.Add(2 * time.Minute)
	expired := &jobposting.Listing{Active: true, IsVisible: true, ID: "expired", DatePosted: pollTime.Add(-2 * time.Hour).Unix()}
	feed = append(feed, late, late, tied, expired)
	pending, _ = observer.recentListings(feed, pollTime)
	if len(pending) != 2 || pending[0] != tied || pending[1] != late {
		t.Fatal("expected only the two new IDs, newest first")
	}
}

func TestJobFeeds(t *testing.T) {
	now := time.Now()
	for _, feed := range []string{"internship", "new_grad"} {
		t.Run(feed, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/down" {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				fmt.Fprintf(w, `[
					{"id":"a","category":"Software Engineering","date_posted":%[1]d,"active":true,"is_visible":true},
					{"id":"a","date_posted":%[1]d,"active":true,"is_visible":true},
					{"id":"b","category":"Data Science, AI & Machine Learning","date_posted":%[2]d,"active":true,"is_visible":true},
					{"id":"hidden","date_posted":%[1]d,"active":true,"is_visible":false},
					{"id":"inactive","date_posted":%[1]d,"active":false,"is_visible":true},
					{"id":"expired","date_posted":1,"active":true,"is_visible":true}
				]`, now.Unix(), now.Unix()-1)
			}))
			defer server.Close()
			down := NewObserver(time.Second, server.URL+"/down", feed, nil)
			if err := down.fetchAndUpdateListings(t.Context()); err == nil {
				t.Fatal("expected feed error")
			}
			o := NewObserver(time.Second, server.URL, feed, nil)
			listings, err := o.fetchListings(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			pending, _ := o.recentListings(listings, now)
			if len(pending) != 2 || pending[0].Category != "Software" || pending[1].Category != "AI/ML/Data" {
				t.Fatalf("unexpected listings: %+v", pending)
			}
		})
	}
}

func TestQueueByJobType(t *testing.T) {
	dsn := os.Getenv("OBSERVER_TEST_DSN")
	if dsn == "" {
		t.Skip("set OBSERVER_TEST_DSN to a migrated test database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TEMP TABLE subscribers (LIKE public.subscribers INCLUDING ALL);
		CREATE TEMP TABLE job_postings (LIKE public.job_postings INCLUDING ALL);
		CREATE TEMP TABLE resume_generation_queue (LIKE public.resume_generation_queue INCLUDING ALL);
		CREATE TEMP TABLE job_description_fetch_queue (LIKE public.job_description_fetch_queue INCLUDING ALL);
		SET search_path TO pg_temp;
		INSERT INTO subscribers (id,chat_id,preferences) VALUES (gen_random_uuid(),1,'{Software}');
		INSERT INTO subscribers (id,chat_id,preferences,job_type_preference)
		VALUES (gen_random_uuid(),2,'{Software}','new_grad'),(gen_random_uuid(),3,'{Hardware}','new_grad');
	`)
	if err != nil {
		t.Fatal(err)
	}

	intern := &jobposting.Listing{ID: "00000000-0000-0000-0000-000000000001", URL: "/intern", Category: "Software", Source: "Simplify"}
	grad := &jobposting.Listing{ID: "00000000-0000-0000-0000-000000000002", URL: "/grad", Category: "Software", Source: "Simplify"}
	duplicate := &jobposting.Listing{ID: "00000000-0000-0000-0000-000000000003", URL: intern.URL, Category: "Software"}
	add := func(feed string, listings ...*jobposting.Listing) {
		t.Helper()
		o := NewObserver(time.Second, "", feed, db)
		if err := o.processListings(t.Context(), listings); err != nil {
			t.Fatal(err)
		}
	}
	add("internship", intern)
	add("new_grad", grad, intern, duplicate)
	var matches, total int
	err = db.QueryRow(`
		SELECT count(*) FILTER (WHERE (s.chat_id=1 AND j.url='/intern') OR (s.chat_id=2 AND j.url='/grad')), count(*)
		FROM resume_generation_queue r JOIN subscribers s ON s.id=r.subscriber_id
		JOIN job_postings j ON j.id=r.job_posting_id WHERE j.source='Simplify'
	`).Scan(&matches, &total)
	if err != nil || matches != 2 || total != 2 {
		t.Fatal(matches, total, err)
	}
	if _, err := db.Exec("UPDATE subscribers SET job_type_preference='new_grad' WHERE chat_id=1"); err != nil {
		t.Fatal(err)
	}
	add("new_grad", grad)
	if err := db.QueryRow("SELECT count(*) FROM resume_generation_queue").Scan(&total); err != nil || total != 2 {
		t.Fatal("replayed jobs", total, err)
	}
}
