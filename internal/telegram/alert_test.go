package telegram

import (
	"database/sql"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func TestAlertCaption(t *testing.T) {
	a := Alert{Role: "GIS\nIntern", Category: "AI/ML/Data", JobType: "internship"}
	for level, label := range map[string]string{
		"Low match":    "🟥 Low Match",
		"Fair match":   "🟧 Fair Match",
		"Good match":   "🟨 Good Match",
		"Strong match": "🟩 Strong Match",
	} {
		a.MatchLevel = sql.NullString{String: level, Valid: true}
		want := "- Role: GIS Intern\n- Category: AI/ML/Data\n- Job type: Internship\n" + label
		if got := a.caption(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	a.Role = strings.Repeat("🚀", 2000)
	a.JobType = "new_grad"
	if got := a.caption(); len(utf16.Encode([]rune(got))) > 1024 || !strings.Contains(got, "\n- Job type: New Grad\n") {
		t.Fatal(got)
	}
}

func TestAlertCompany(t *testing.T) {
	a := Alert{CompanyName: " Interfor\n& Co ", Role: "GIS <Intern>", Category: "AI & Data", JobType: "internship",
		MatchLevel: sql.NullString{String: "Fair match", Valid: true}}
	want := "- <b>Interfor &amp; Co</b>\n- Role: GIS &lt;Intern&gt;\n- Category: AI &amp; Data\n- Job type: Internship\n🟧 Fair Match"
	if got := a.caption(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResumeFilename(t *testing.T) {
	for _, tc := range []struct{ first, last, want string }{
		{"Jane", "Doe", "Jane_Doe_Resume.pdf"},
		{" José ", "de León", "José_de_León_Resume.pdf"},
		{"Sam", "", "Sam_Resume.pdf"},
		{"", "", "Resume.pdf"},
	} {
		a := Alert{FirstName: tc.first, LastName: tc.last}
		if got := a.filename(); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}

	a := Alert{FirstName: strings.Repeat("é", 300)}
	if name := a.filename(); len(name) > 255 || !utf8.ValidString(name) {
		t.Fatal(name)
	}
}

func TestMinimumMatch(t *testing.T) {
	for _, tc := range []struct {
		minimum                 string
		low, fair, good, strong bool
	}{
		{"Low match", true, true, true, true},
		{"Fair match", false, true, true, true},
		{"Good match", false, false, true, true},
		{"Strong match", false, false, false, true},
	} {
		a := Alert{MinimumMatch: tc.minimum}
		if a.meetsMinimumMatch() {
			t.Error("unscored alert passed")
		}
		for level, want := range map[string]bool{"Low match": tc.low, "Fair match": tc.fair, "Good match": tc.good, "Strong match": tc.strong} {
			a.MatchLevel = sql.NullString{String: level, Valid: true}
			if a.meetsMinimumMatch() != want {
				t.Errorf("minimum %s, score %s, want %t", tc.minimum, level, want)
			}
		}
	}
}
