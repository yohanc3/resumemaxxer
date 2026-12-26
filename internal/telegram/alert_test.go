package telegram

import (
	"database/sql"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestAlertCaption(t *testing.T) {
	a := Alert{CompanyName: "A&B", Role: "Backend\nEngineer", Category: "Software", JobType: "internship"}
	for _, level := range []string{"Limited match", "Fair match", "Good match", "Strong match"} {
		a.MatchLevel = sql.NullString{String: level, Valid: true}
		want := "New job dropped at A&B for the role Backend Engineer\n" + level + " · Software · Internship"
		if got := a.caption(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	a = Alert{CompanyName: "Acme", JobType: "unknown"}
	if got := a.caption(); got != "New job dropped at Acme\nMatch unavailable" {
		t.Fatal(got)
	}
	a.Role = strings.Repeat("🚀", 2000)
	a.JobType = "new_grad"
	if got := a.caption(); len(utf16.Encode([]rune(got))) > 1024 || !strings.HasSuffix(got, " · New grad") {
		t.Fatal(got)
	}
}
