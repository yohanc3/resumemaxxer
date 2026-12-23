package observer

import (
	"testing"
	"time"

	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
)

func TestLateListingsAfterIdlePoll(t *testing.T) {
	now := time.Now()
	observer := NewObserver(time.Second, "", nil)
	first := &jobposting.Listing{ID: "first", DatePosted: now.Unix()}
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

	late := &jobposting.Listing{ID: "late", DatePosted: now.Add(-time.Hour).Unix()}
	tied := &jobposting.Listing{ID: "tied", DatePosted: first.DatePosted}
	pollTime := now.Add(2 * time.Minute)
	expired := &jobposting.Listing{ID: "expired", DatePosted: pollTime.Add(-2 * time.Hour).Unix()}
	feed = append(feed, late, late, tied, expired)
	pending, _ = observer.recentListings(feed, pollTime)
	if len(pending) != 2 || pending[0] != tied || pending[1] != late {
		t.Fatal("expected only the two new IDs, newest first")
	}
}
