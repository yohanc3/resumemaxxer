package llm

import (
	"context"
)

type ResumeLLM interface {
	// Modifies user's resume experience/project descriptions and skills according to a job description
	//
	// It returns a [ResumeElements] object, which holds the new resume's information
	CreateResumeElements(
		ctx context.Context,
		resumeElements *ResumeElements,
		jobDescription string,
	) (*ResumeElements, error)

	// Parses a resume in string format into a structured format ([ResumeElements])
	GetResumeElements(ctx context.Context, resume string, prompt string) (*ResumeElements, error)
}

type ResumeElements struct {
	Header     Header
	Education  []Education
	Experience []Experience
	Projects   []Project
	Skills     map[string][]string
}

type TailoredResumeElements struct {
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
