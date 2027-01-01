package jobpostingdescriptionfetcher

import (
	"encoding/json"
	"errors"
	"html"
	"reflect"
	"strings"
	"testing"
)

const intro = "Build Go services for a payments team. Review pull requests, investigate outages and document how to restore service. Work with engineers and product designers to test new checkout flows and improve the reliability of payments for small businesses."

func metadataScript(description string) string {
	raw, _ := json.Marshal(description)
	return `<script type="application/ld+json">[{"@graph":[{"@type":"Organization"},{"@type":["JobPosting"],"description":` + string(raw) + `}]}]</script>`
}

func TestDescription(t *testing.T) {
	body := "<p><strong>RESPONSIBILITIES</strong></p><p>" + intro + "</p><ul><li><p>Write <b>Go</b> tests</p></li><li>Review APIs</li></ul><p>Remote</p>"
	want := []Block{{"heading", "RESPONSIBILITIES"}, {"paragraph", intro}, {"bullet", "Write Go tests"}, {"bullet", "Review APIs"}, {"paragraph", "Remote"}}
	for _, tc := range []struct{ name, source, page string }{
		{"Workday", "container", metadataScript(intro) + `<div data-automation-id="jobPostingDescription">` + body + `<form>First name</form></div>`},
		{"custom careers page", "container", `<div class="JobContent_job-content__rich-text__abc">` + body + `<p>Apply now.</p><p>#LI-DNI</p></div>`},
		{"nested", "container", `<div id="job-description"><div class="job-description">` + body + `</div></div>`},
		{"metadata", "json-ld", metadataScript(html.EscapeString(body))},
		{"plain", "json-ld", metadataScript("RESPONSIBILITIES\n" + intro + "\n• Write Go tests\n- Review APIs\nRemote")},
		{"irregular", "content", "<nav>Home</nav><main><a>Back to Job Openings</a>" + body + "<button>Donate</button><h2>Related jobs</h2><p>Other role</p></main>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := extract(tc.page)

			if err != nil || d.Source != tc.source || !reflect.DeepEqual(d.Blocks, want) {
				t.Fatalf("%v: %+v", err, d)
			}
			if !strings.HasSuffix(d.Text(), "\n- Write Go tests\n- Review APIs\nRemote") {
				t.Fatal(d.Text())
			}
		})
	}
}

func TestRejectUnusablePages(t *testing.T) {
	for _, page := range []string{"<main>Access denied</main>", "<nav>Requirements " + intro + "</nav>", "<main>" + intro + "</main>", metadataScript(intro) + metadataScript(intro+" second"), `<script type="application/ld+json">{bad json}</script>`} {
		if d, err := extract(page); !errors.Is(err, errNoDescription) {
			t.Fatalf("unexpected extraction: %+v", d)
		}
	}
}

func TestPostingURL(t *testing.T) {
	for from, want := range map[string]string{
		"https://jobs.lever.co/team/id/apply?ref=feed":  "https://jobs.lever.co/team/id?ref=feed",
		"https://jobs.ashbyhq.com/team/id/application/": "https://jobs.ashbyhq.com/team/id",
		"https://apply.workable.com/team/j/id/apply":    "https://apply.workable.com/team/j/id",
		"https://example.org/apply":                     "https://example.org/apply",
	} {
		if got, err := postingURL(from); err != nil || got != want {
			t.Errorf("%s: %s, %v", from, got, err)
		}
	}
}

func TestSeparatePostingSections(t *testing.T) {
	page := `<script type="application/ld+json">{
  "@type":"JobPosting",
  "description":"` + intro + `",
  "responsibilities":"Build new services&nbsp;Test database migrations&nbsp;Review proposed changes",
  "qualifications":"<ul><li>Go and SQL</li><li>Experience with PostgreSQL</li></ul>"
 }</script>`
	d, err := extract(page)
	want := []Block{
		{"paragraph", intro},
		{"heading", "Responsibilities"},
		{"bullet", "Build new services"},
		{"bullet", "Test database migrations"},
		{"bullet", "Review proposed changes"},
		{"heading", "Qualifications"},
		{"bullet", "Go and SQL"},
		{"bullet", "Experience with PostgreSQL"},
	}
	if err != nil || !reflect.DeepEqual(d.Blocks, want) {
		t.Fatalf("%v: %+v", err, d)
	}
}

func TestMetadataFormatting(t *testing.T) {
	d := metadataBlocks("##  \n## Role Overview\nWhat You'll Do\n* Write code\n* Review changes\n#Hiring\n$52 CAD")
	d.addSection("Qualifications", "Experience with Go&nbsp;and&nbsp;SQL")
	d.addSection("Qualifications", "Experience with Go and SQL")
	want := []Block{
		{"heading", "Role Overview"}, {"heading", "What You'll Do"},
		{"bullet", "Write code"}, {"bullet", "Review changes"},
		{"paragraph", "#Hiring"}, {"paragraph", "$52 CAD"},
		{"heading", "Qualifications"}, {"paragraph", "Experience with Go and SQL"},
	}
	if !reflect.DeepEqual(d.Blocks, want) {
		t.Fatalf("%+v", d)
	}
}
