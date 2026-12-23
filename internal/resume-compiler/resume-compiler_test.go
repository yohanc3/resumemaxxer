package resumecompiler

import (
	"context"
	"testing"

	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/llm"
)

var resumeElements = llm.ResumeElements{
	Header: llm.Header{
		FirstName:    "Yohance",
		LastName:     "Williams",
		Email:        "balamyohance@gmail.com",
		GithubLink:   "https://github.com/yohanc3",
		LinkedinLink: "https://www.linkedin.com/in/yohanc3",
		PhoneNumber:  "314-940-2059",
		RelevantCoursework: []string{
			"Data Structures & Algorithms", "Database Design", "Software Development",
			"Discrete Mathematics", "Artificial Intelligence", "Machine Learning",
		},
		LeadershipAndActivities: []string{
			"ACM (Vice-President)",
			"Teaching Assistant (Software Development & Intro to CS)",
			"Resident Hall Assistant",
		},
	},
	Education: []llm.Education{
		{
			School:             "Illinois Wesleyan University",
			SchoolLocation:     "Bloomington, IL",
			DegreeType:         "Bachelor of Science",
			Degree:             "Computer Science",
			ExpectedGraduation: "May 2028",
			GPA:                "3.7",
		},
	},
	Experience: []llm.Experience{
		{
			CompanyName: "Mastercard",
			Role:        "Software Engineer Intern",
			StartDate:   "June 2026",
			EndDate:     "August 2026",
			Location:    "St. Louis, MO",
			Bulletpoints: []llm.Bulletpoint{
				{Segments: []llm.TextSegment{
					{Text: "Built a"},
					{Text: "Go/gRPC", Bold: true},
					{Text: "xDS observability service saving"},
					{Text: "4,900+ engineering hrs/yr", Bold: true},
					{Text: "of manual checks by tracking config propagation from control plane to data plane on"},
					{Text: "5,000", Tilde: true},
					{Text: "edge payment-entry nodes"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Built the Docker lifecycle manager for an MCP-first AI app, replacing manual MCP server setup and cutting maintenance time from 2-3 hrs/month to 15 min for"},
					{Text: "5,000 non-technical users", Bold: true, Tilde: true},
				}},
			},
		},
		{
			CompanyName: "Starbreak (Startup)",
			Role:        "Software Engineer",
			StartDate:   "July 2025",
			EndDate:     "March 2026",
			Location:    "New York City, NY",
			Bulletpoints: []llm.Bulletpoint{
				{Segments: []llm.TextSegment{
					{Text: "Built a RAG pipeline on Cloudflare R2 with SQL-based vector search, serving 5GB/user stores at"},
					{Text: "5--15ms", Bold: true},
					{Text: "query latency so users get instant answers grounded in their own data"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Implemented isolated-environment deployments via"},
					{Text: "CI/CD", Bold: true},
					{Text: "pipelines, saving"},
					{Text: "12-20 engineering hrs/month", Bold: true, Tilde: true},
					{Text: "in manual deployment work, enabling safer and faster releases"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Built a business analyst AI agent integrating REST APIs across Amazon Seller Central, QuickBooks, Meta Ads"},
					{IsAmpersand: true},
					{Text: "Shopify, saving 4-6 hours in cross-platform business analysis"},
				}},
			},
		},
		{
			CompanyName: "Keepsake (Legal Tech Startup)",
			Role:        "Software Engineer",
			StartDate:   "July 2024",
			EndDate:     "March 2025",
			Location:    "Remote",
			Bulletpoints: []llm.Bulletpoint{
				{Segments: []llm.TextSegment{
					{Text: "Cut intake time from"},
					{Text: "1-2 hrs to", Bold: true, Tilde: true},
					{Text: "20m", Bold: true, Tilde: true},
					{Text: "per attorney client by replacing paper/Google Docs forms with a full-stack React.js"},
					{IsAmpersand: true},
					{Text: "MongoDB intake system, eliminating a major productivity drain"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Built an internal framework with React hooks, standardized APIs and automatic role-based access for standard intake form usage, replacing duplicated logic app-wide"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Cut server memory usage"},
					{Text: "34", Bold: true, Tilde: true, Percentage: true},
					{Text: "by implementing presigned URLs so files skip the backend, while migrating file storage from"},
					{Text: "AWS S3", Bold: true},
					{Text: "to Google Cloud Storage"},
				}},
			},
		},
	},
	Projects: []llm.Project{
		{
			ProjectName: "ResumeMaxxer",
			StartDate:   "July 2026",
			EndDate:     "Present",
			Bulletpoints: []llm.Bulletpoint{
				{Segments: []llm.TextSegment{
					{Text: "Built a Go/gRPC platform that finds new job postings and auto-tailors resumes, cutting internship discovery + tailoring from"},
					{Text: "24-48 hrs to 15 min", Bold: true},
					{Text: "so my applications could land as early as possible"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Designed a resilient event-driven pipeline with"},
					{Text: "retry", Bold: true},
					{IsAmpersand: true, Bold: true},
					{Text: "dead-letter queues", Bold: true},
					{Text: "so postings are processed idempotently and alerts reach users via Telegram without loss or duplicates"},
				}},
			},
	},
		{
			ProjectName: "DigReddit",
			StartDate:   "April 2025",
			EndDate:     "August 2025",
			Bulletpoints: []llm.Bulletpoint{
				{Segments: []llm.TextSegment{
					{Text: "Built a real-time lead platform on Cloudflare Workers"},
					{IsAmpersand: true},
					{Text: "AWS handling"},
					{Text: "1.7M posts", Bold: true, Tilde: true},
					{IsAmpersand: true, Bold: true},
					{Text: "8.6M comments/day", Bold: true},
					{Text: "at"},
					{Text: "8s", Tilde: true},
					{Text: "latency, significantly reducing users' client discovery by removing manual scrolling"},
				}},
				{Segments: []llm.TextSegment{
					{Text: "Improved lead-qualification accuracy with Aho-Corasick keyword filtering and Llama 3 analysis, qualifying posts in"},
					{Text: "3s", Bold: true, Tilde: true},
					{Text: "so users see only relevant, high-intent prospects"},
				}},
			},
		},
	},
	Skills: map[string][]string{
		"Languages":        {"JavaScript/TypeScript", "SQL", "HTML/CSS", "Go", "Python", "C/C++"},
		"Frameworks/Tools": {"PostgreSQL", "AWS", "Google Cloud", "Docker", "MongoDB", "GitHub Actions", "Git", "Cloudflare", "xDS"},
		"Libraries":        {"React.js", "Node.js", "gRPC", "Flask"},
	},
}

func TestCompileResume(t *testing.T) {
	r, cleanup, _ := NewResumeCompiler()
	defer cleanup()
	q := &jobposting.QueueJob{
		ID: "123",
		JobPostingID: "jobposting_fakeid",
		JobPostingDescription: "hello",
		SubscriberID: "fakesubscriber",
		Retries: 3,
		Status: "fakestatus",
	}
	got, _, err := r.CompileResume(context.Background(), &resumeElements, q)
	if err != nil {
		t.Fatalf("error: %s", err.Error())
	}

	t.Log("got: \n" + string(got))

}

func TestBulletSymbols(t *testing.T) {
	for _, tc := range []struct {
		segment llm.TextSegment
		want    string
	}{
		{llm.TextSegment{Text: "34", Tilde: true, Percentage: true}, `${\sim}34$\%`},
		{llm.TextSegment{Text: "5,000 users", Tilde: true}, `${\sim}5,000$ users`},
		{llm.TextSegment{Text: "∼1.7M posts", Tilde: true}, `${\sim}1.7$M posts`},
		{llm.TextSegment{Text: "Cut R&D by ~48% and ∼ 10%"}, `Cut R\&D by ${\sim}48$\% and ${\sim}10$\%`},
		{llm.TextSegment{Text: `R\&D`}, `R\&D`},
		{llm.TextSegment{IsAmpersand: true}, `\&`},
	} {
		got := bulletpointsToText([]llm.Bulletpoint{{Segments: []llm.TextSegment{tc.segment}}})
		want := "\n\\resumeItem{" + tc.want + " }"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
