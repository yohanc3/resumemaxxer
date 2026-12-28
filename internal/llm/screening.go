package llm

import (
	"fmt"
	"slices"
	"strings"
)

// The screening response is a single digit, ordered from 1 (Low) to 4 (Strong).
var MatchLevels = []string{"Low match", "Fair match", "Good match", "Strong match"}

func MeetsMinimumMatch(level, minimum string) bool {
	threshold := slices.Index(MatchLevels, minimum)
	return threshold >= 0 && slices.Index(MatchLevels, level) >= threshold
}

// Keep evidence from the original resume without contact details or formatting flags.
func (r *ResumeElements) ScreeningProfile() string {
	var profile strings.Builder
	var skills []string
	for _, group := range r.Skills {
		skills = append(skills, group...)
	}
	slices.Sort(skills)
	fmt.Fprintln(&profile, "Skills:", strings.Join(skills, ", "))
	for _, e := range r.Education {
		fmt.Fprintln(&profile, e.DegreeType, e.Degree, e.ExpectedGraduation, strings.Join(e.RelevantCoursework, ", "))
	}
	fmt.Fprintln(&profile, strings.Join(r.Header.RelevantCoursework, ", "))

	// Limit each role or project to its first two bullets to keep screening short.
	writeHighlights := func(points []Bulletpoint) {
		for _, point := range points[:min(2, len(points))] {
			for _, segment := range point.Segments {
				profile.WriteString(segment.Text)
				if segment.Percentage {
					profile.WriteString("%")
				}
				profile.WriteString(" ")
			}
			profile.WriteString("\n")
		}
	}

	for _, e := range r.Experience {
		fmt.Fprintln(&profile, e.Role, e.StartDate, e.EndDate)
		writeHighlights(e.Bulletpoints)
	}
	for _, p := range r.Projects {
		fmt.Fprintln(&profile, p.ProjectName, p.Role)
		writeHighlights(p.Bulletpoints)
	}
	return strings.TrimSpace(profile.String())
}
