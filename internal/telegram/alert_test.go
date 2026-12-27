package telegram

import (
	"database/sql"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func TestAlertCaption(t *testing.T) {
	a := Alert{CompanyName: "Interfor", Role: "GIS\nIntern", Category: "AI/ML/Data", JobType: "internship"}
	for level, label := range map[string]string{
		"Fair match":   "🟥 Fair Match",
		"Good match":   "🟨 Good Match",
		"Strong match": "🟩 Strong Match",
	} {
		a.MatchLevel = sql.NullString{String: level, Valid: true}
		want := "- GIS Intern\n- AI/ML/Data\n- Internship\n" + label
		if got := a.caption(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if got := a.filename(); got != "GIS Intern at Interfor - "+label+".pdf" {
			t.Fatal(got)
		}
	}

	a.Role = strings.Repeat("🚀", 2000)
	a.JobType = "new_grad"
	if got := a.caption(); len(utf16.Encode([]rune(got))) > 1024 || !strings.Contains(got, "\n- New Grad\n") {
		t.Fatal(got)
	}
	if name := a.filename(); len(name) > 255 || !utf8.ValidString(name) {
		t.Fatal(name)
	}
}

func TestMinimumMatch(t *testing.T) {
	for _, tc := range []struct {
		minimum            string
		fair, good, strong bool
	}{
		{"Fair match", true, true, true},
		{"Good match", false, true, true},
		{"Strong match", false, false, true},
	} {
		a := Alert{MinimumMatch: tc.minimum}
		if a.meetsMinimumMatch() {
			t.Error("unscored alert passed")
		}
		for level, want := range map[string]bool{"Fair match": tc.fair, "Good match": tc.good, "Strong match": tc.strong} {
			a.MatchLevel = sql.NullString{String: level, Valid: true}
			if a.meetsMinimumMatch() != want {
				t.Errorf("minimum %s, score %s, want %t", tc.minimum, level, want)
			}
		}
	}
}
