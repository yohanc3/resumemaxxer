package jobdelegator

import (
	"context"
	"errors"
	"strings"
	"testing"

	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/llm"
	resumehandler "github.com/yohanc3/resumemaxxer/internal/resume-handler"
)

type screeningModel struct {
	llm.ResumeLLM
	score                             string
	screens, generations              int
	profile, requirements, savedScore string
}

func (m *screeningModel) ScreenMatch(_ context.Context, profile, category, requirements string) (string, error) {
	m.screens++
	m.profile, m.requirements = profile, requirements
	return m.score, nil
}

func (m *screeningModel) CreateResumeElements(_ context.Context, _ *llm.ResumeElements, _, _ string, _ []string, match string) (*llm.TailoredResumeElements, error) {
	m.generations++
	m.savedScore = match
	return nil, errors.New("simulate failed tailoring")
}

func TestScreenBeforeTailoring(t *testing.T) {
	db := detailsDB(t)
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	// Temporary tables keep these queue and retry tests isolated from real subscribers.
	exec(`
		CREATE TEMP TABLE subscribers (LIKE public.subscribers INCLUDING ALL);
		CREATE TEMP TABLE parsed_resumes (LIKE public.parsed_resumes INCLUDING ALL);
		CREATE TEMP TABLE resume_generation_queue (LIKE public.resume_generation_queue INCLUDING ALL);
		INSERT INTO subscribers (id,chat_id,preferences,minimum_match)
			VALUES (gen_random_uuid(),42,'{Software}','Good match');
		INSERT INTO parsed_resumes (subscriber_id, parsed_resume)
			SELECT id, '{"Header":{"Email":"private@example.org"},"Skills":{"Languages":["Go"]}}' FROM subscribers;
		INSERT INTO job_postings (id,category,formatted_description,requirements,details_status)
			VALUES (gen_random_uuid(),'Software','Build APIs plus benefits','Build APIs','ready');
		INSERT INTO resume_generation_queue (subscriber_id,job_posting_id,job_posting_url,company_name)
			SELECT s.id,j.id,'/apply','Example' FROM subscribers s CROSS JOIN job_postings j;
	`)

	model := &screeningModel{score: "Fair match"}
	j := NewJobDelegator(db, 0, resumehandler.NewResumeHandler(db, nil, model, nil), nil, nil, 1)
	poll := func() {
		t.Helper()
		if err := j.DelegateJobs(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	var skipped bool
	err := db.QueryRow(`
		SELECT status='skipped' AND match_level='Fair match' AND retries=0 AND generated_resume IS NULL
		FROM resume_generation_queue
	`).Scan(&skipped)
	if err != nil || !skipped || model.screens != 1 || model.generations != 0 {
		t.Fatalf("unexpected rejection: %v %+v", err, model)
	}
	if !strings.Contains(model.profile, "Go") || strings.Contains(model.profile, "private") || model.requirements != "Build APIs" {
		t.Fatalf("unexpected screening input: %+v", model)
	}

	// A passing job that fails during tailoring should only repeat the tailoring request.
	exec("UPDATE resume_generation_queue SET status='create_tailored_resume', match_level=NULL")
	model.score = "Good match"
	poll()
	poll()
	if model.screens != 2 || model.generations != 2 || model.savedScore != "Good match" {
		t.Fatalf("did not reuse screen: %+v", model)
	}

	exec("UPDATE subscribers SET minimum_match='Strong match'")
	poll()
	if model.screens != 2 || model.generations != 2 {
		t.Fatal("a stricter minimum should reject the cached score without another request")
	}

	exec("UPDATE subscribers SET minimum_match='Low match'; UPDATE resume_generation_queue SET status='create_tailored_resume',match_level=NULL,retries=0")
	poll()
	if model.screens != 2 || model.generations != 3 || model.savedScore != "" {
		t.Fatalf("Low+ must go straight to combined tailoring: %+v", model)
	}
}

func TestDeliveryAfterRestartOrAlertToggle(t *testing.T) {
	db := detailsDB(t)
	_, err := db.Exec(`
 CREATE TEMP TABLE subscribers (LIKE public.subscribers INCLUDING ALL);
 CREATE TEMP TABLE resume_generation_queue (LIKE public.resume_generation_queue INCLUDING ALL);
 INSERT INTO subscribers (id,chat_id) VALUES(gen_random_uuid(),42);
 INSERT INTO resume_generation_queue(subscriber_id,job_posting_id,company_name,job_posting_url)
 SELECT id,gen_random_uuid(),'test','test' FROM subscribers`)
	if err != nil {
		t.Fatal(err)
	}
	j := jobDelegator{db: db}
	var job jobposting.QueueJob
	if err := db.QueryRow("SELECT id,subscriber_id FROM resume_generation_queue").Scan(&job.ID, &job.SubscriberID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		enabled      bool
		before, want string
	}{
		{true, "create_tailored_resume", "deliver"},
		{false, "create_tailored_resume", "done"},
		{true, "skipped", "skipped"},
	} {
		if _, err = db.Exec("UPDATE subscribers SET is_telegram_enabled=$1", tc.enabled); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE resume_generation_queue SET status=$1", tc.before); err != nil {
			t.Fatal(err)
		}
		if err = j.checkpoint(t.Context(), &job); err != nil {
			t.Fatal(err)
		}
		var got string
		if err = db.QueryRow("SELECT status FROM resume_generation_queue").Scan(&got); err != nil || got != tc.want {
			t.Fatal(got, tc.want, err)
		}
	}
}
