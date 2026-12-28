package llm

import (
	"context"
)

type ResumeLLM interface {
	ScreenMatch(ctx context.Context, profile, category, requirements string) (string, error)

	// Only assess fit during tailoring if there is no saved screening result.
	CreateResumeElements(
		ctx context.Context,
		resumeElements *ResumeElements,
		jobDescription, category string,
		preferences []string,
		matchLevel string,
	) (*TailoredResumeElements, error)

	// Parses a resume in string format into a structured format ([ResumeElements])
	GetResumeElements(ctx context.Context, resume string, prompt string) (*ResumeElements, error)
}

type JobDetails struct {
	Requirements string `json:"requirements"`
	Role         string `json:"role"`
	JobType      string `json:"job_type" jsonschema:"enum=internship,enum=new_grad,enum=unknown"`
	F1Acceptance string `json:"f1_acceptance" jsonschema:"enum=accepted,enum=excluded,enum=unknown"`
}

type ResumeElements struct {
	Header     Header
	Education  []Education
	Experience []Experience
	Projects   []Project
	Skills     map[string][]string
}

type TailoredResumeElements struct {
	MatchLevel string `json:"match_level" jsonschema:"enum=Low match,enum=Fair match,enum=Good match,enum=Strong match"`
	ResumeContent
}

type ResumeContent struct {
	Experience []Experience
	Projects   []Project
	Skills     map[string][]string
}

type Header struct {
	FirstName               string
	LastName                string
	Email                   string
	GithubLink              string
	LinkedinLink            string
	PhoneNumber             string
	RelevantCoursework      []string
	LeadershipAndActivities []string
}

type Education struct {
	School               string
	SchoolLocation       string // City, State if in the US, or City, Country if not
	DegreeType           string // Bachelors, Masters, PhD, etc.
	Degree               string // Computer Science, Philosophy, etc.
	ExpectedGraduation   string
	GPA                  string
	RelevantCoursework   []string
	LeadershipActivities []string
}

type Experience struct {
	CompanyName  string
	Role         string
	StartDate    string // [Month] [Year]
	EndDate      string // [Month] [Year]
	Location     string // [City, State] or [City, Country]
	Bulletpoints []Bulletpoint
}

type Project struct {
	ProjectName  string
	Role         string
	StartDate    string
	EndDate      string
	Bulletpoints []Bulletpoint
}

type Bulletpoint struct {
	Segments []TextSegment
}

// Allows for text segments to be bolded, and have a metric added
type TextSegment struct {
	Text        string
	Bold        bool
	Tilde       bool
	Percentage  bool
	IsAmpersand bool
}
