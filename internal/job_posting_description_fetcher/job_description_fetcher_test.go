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
		"https://example.org/apply":                     "https://example.org/apply",
	} {
		if got, err := postingURL(from); err != nil || got != want {
			t.Errorf("%s: %s, %v", from, got, err)
		}
	}
}
