package resumecompiler

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/llm"
)

// productionize this section: create tempDir on startup of job-delegator, wire it all up, then do a final end-to-end

type ResumeCompiler struct {
	TempDir string
}

func NewResumeCompiler() (*ResumeCompiler, func() error, error) {
	tempDir, err := os.MkdirTemp("", "resumes-*")
	if err != nil {
		return nil, nil, err
	}

	cleanup := func() error {
		if err := os.RemoveAll(tempDir); err != nil {
			return err
		}

		return nil
	}

	return &ResumeCompiler{TempDir: tempDir}, cleanup, nil
}

func (r *ResumeCompiler) CompileResume(
	ctx context.Context,
	resumeElements *llm.ResumeElements,
	queueJob *jobposting.QueueJob,
) ([]byte, string, error) {

	latex, err := r.ResumeElementsToLatex(resumeElements)

	// File name format: <subscriber_id>_<job_posting_id>_<random_string[length=5]>
	filename := strings.ToLower(
		fmt.Sprintf("%s_%s_%s", queueJob.SubscriberID, queueJob.JobPostingID, rand.Text()[:6]),
	)
	cmd := exec.CommandContext(
		ctx,
		"pdflatex",
		"-output-directory="+r.TempDir,
		"-jobname="+filename,
		"-halt-on-error",
		"-interaction=nonstopmode",
		`\input{/dev/stdin}`,
	)

	cmd.Stdin = strings.NewReader(latex)

	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, "", fmt.Errorf("error when running pdflatex: %s", out)
	}

	docPath := filepath.Join(r.TempDir, filename+".pdf")
	fileBytes, err := os.ReadFile(docPath)
	if err != nil {
		return nil, "", fmt.Errorf("error when reading pdflatex doc: %w", err)
	}

	return fileBytes, latex, nil
}

func profileURLText(link string) string {
	link = strings.TrimSpace(link)
	link = strings.TrimPrefix(link, "https://")
	link = strings.TrimPrefix(link, "http://")
	return strings.TrimPrefix(link, "www.")
}

func contactInfo(header llm.Header) string {
	var contacts []string
	if email := strings.TrimSpace(header.Email); email != "" {
		contacts = append(contacts, fmt.Sprintf(`\href{mailto:%s}{\underline{%s}}`, latexText(email), latexText(email)))
	}
	for _, link := range []string{header.GithubLink, header.LinkedinLink} {
		if profile := profileURLText(link); profile != "" {
			contacts = append(contacts, `\nolinkurl{`+profile+`}`)
		}
	}
	if phone := strings.TrimSpace(header.PhoneNumber); phone != "" {
		contacts = append(contacts, `\underline{`+latexText(phone)+`}`)
	}
	return strings.Join(contacts, ` $|$ `)
}

func (r *ResumeCompiler) ResumeElementsToLatex(resumeElements *llm.ResumeElements) (string, error) {
	resumeTemplateLatex := GetResumeTemplate()

	educationText := ""
	experienceText := ""
	projectsText := ""
	skillsText := ""

	// Education section
	for _, education := range resumeElements.Education {
		educationText += fmt.Sprintf(
			`\resumeSubheading
				{%s}{%s}
				{%s}{\textbf{Expected Graduation: %s}}
			`,
			latexText(education.School),
			latexText(education.SchoolLocation),
			latexText(education.DegreeType),
			latexText(education.ExpectedGraduation),
		)
	}

	// Experience section
	for _, experience := range resumeElements.Experience {

		bulletpointsText := bulletpointsToText(experience.Bulletpoints)

		experienceText += fmt.Sprintf(
			`\resumeSubheading
      			{%s}{%s -- %s}
      			{%s}{%s}
      			\resumeItemListStart
					%s
      			\resumeItemListEnd
			`,
			latexText(experience.Role),
			latexText(experience.StartDate),
			latexText(experience.EndDate),
			latexText(experience.CompanyName),
			latexText(experience.Location),
			bulletpointsText,
		)
	}

	// Projects section
	for _, project := range resumeElements.Projects {
		bulletpointsText := bulletpointsToText(project.Bulletpoints)

		projectsText += fmt.Sprintf(
			`\resumeProjectHeading
      			{\textbf{%s}}{%s -- %s}
      			\resumeItemListStart
					%s
      			\resumeItemListEnd
			`,
			latexText(project.ProjectName),
			latexText(project.StartDate),
			latexText(project.EndDate),
			bulletpointsText,
		)
	}

	// Skills section
	for skillSectionTitle, skills := range resumeElements.Skills {
		skillsText += fmt.Sprintf("\\textbf{%s}{: %s}\\\\",
			latexText(skillSectionTitle),
			latexText(strings.Join(skills, ", ")),
		)
	}

	// Replacing all sections of the resume template
	// Header
	resumeTemplateLatex = strings.Replace(
		resumeTemplateLatex,
		"FULL_NAME",
		latexText(resumeElements.Header.FirstName+" "+resumeElements.Header.LastName),
		1,
	)
	resumeTemplateLatex = strings.Replace(
		resumeTemplateLatex,
		"CONTACT_INFO",
		contactInfo(resumeElements.Header),
		1,
	)

	involvement := `
		\begin{itemize}[leftmargin=*]
			RELEVANT_COURSEWORK
			LEADERSHIP_ACTIVITIES
		\end{itemize}
		`

	if len(resumeElements.Header.RelevantCoursework) == 0 &&
		len(resumeElements.Header.LeadershipAndActivities) == 0 {
		resumeTemplateLatex = strings.Replace(resumeTemplateLatex, "INVOLVEMENT", "", 1)
	} else {

		// Adding coursework
		if len(resumeElements.Header.RelevantCoursework) > 0 {
			relevantCoursework := fmt.Sprintf(
				`\item\small{\textbf{Relevant Coursework:} %s}`,
				latexText(strings.Join(resumeElements.Header.RelevantCoursework, ", ")),
			)
			involvement = strings.Replace(
				involvement,
				"RELEVANT_COURSEWORK",
				relevantCoursework,
				1,
			)
		} else {
			involvement = strings.Replace(involvement, "RELEVANT_COURSEWORK", "", 1)
		}

		// Adding leadership & activites
		if len(resumeElements.Header.LeadershipAndActivities) > 0 {
			leadershipAndActivities := fmt.Sprintf(
				`\item\small{\textbf{Leadership \& Activities:} %s}`,
				latexText(strings.Join(resumeElements.Header.LeadershipAndActivities, ", ")),
			)
			involvement = strings.Replace(
				involvement,
				"LEADERSHIP_ACTIVITIES",
				leadershipAndActivities,
				1,
			)
		} else {
			involvement = strings.Replace(involvement, "LEADERSHIP_ACTIVITIES", "", 1)
		}

		resumeTemplateLatex = strings.Replace(resumeTemplateLatex, "INVOLVEMENT", involvement, 1)

	}

	// Education
	resumeTemplateLatex = strings.Replace(resumeTemplateLatex, "EDUCATION", educationText, 1)
	resumeTemplateLatex = strings.Replace(resumeTemplateLatex, "EXPERIENCE", experienceText, 1)
	resumeTemplateLatex = strings.Replace(resumeTemplateLatex, "PROJECTS", projectsText, 1)
	resumeTemplateLatex = strings.Replace(resumeTemplateLatex, "SKILLS", skillsText, 1)

	return resumeTemplateLatex, nil
}

var textEscaper = strings.NewReplacer(`\%`, `\%`, "%", `\%`, `\&`, `\&`, "&", `\&`)
var approximation = regexp.MustCompile(`[~∼](?:\s*[0-9]+(?:[,.][0-9]+)*)?`)

func latexText(text string) string {
	text = textEscaper.Replace(text)
	// Keep the number inside math mode, but leave units and prose outside.
	return approximation.ReplaceAllStringFunc(text, func(match string) string {
		number := strings.TrimLeft(match, "~∼ \t")
		return `${\sim}` + number + "$"
	})
}

func bulletpointsToText(bulletpoints []llm.Bulletpoint) string {

	bulletpointsText := ""

	for _, bulletpoint := range bulletpoints {

		bulletpointText := ""
		// Projects sectionbulletpointText := ""

		for idx, segment := range bulletpoint.Segments {
			segmentText := segment.Text
			if segment.Tilde && !strings.ContainsAny(segmentText, "~∼") {
				segmentText = "~" + segmentText
			}
			segmentText = latexText(segmentText)

			if segment.Percentage && !strings.HasSuffix(strings.TrimSpace(segmentText), "%") {
				segmentText += `\%`
			}

			if segment.Bold {
				segmentText = fmt.Sprintf(`\textbf{%s}`, segmentText)
			}

			if segment.IsAmpersand {
				segmentText = "\\&"
			}

			bulletpointText += segmentText + " "

			// add space only if not last segment
			if idx != len(bulletpoint.Segments)-1 {
				segmentText += " "
			}

		}

		bulletpointsText += fmt.Sprintf("\n\\resumeItem{%s}", bulletpointText)

	}

	return bulletpointsText
}
