package deepseek

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestJobDetails(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Input string
			Text  struct {
				Format struct {
					Schema struct{ Properties map[string]json.RawMessage }
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		props := request.Text.Format.Schema.Properties
		if len(props) != 4 || props["requirements"] == nil || props["role"] == nil || props["job_type"] == nil || props["f1_acceptance"] == nil {
			t.Errorf("unexpected schema: %v", props)
		}
		if !strings.Contains(request.Input, "Developer Intern") || !strings.Contains(request.Input, "Build APIs") || strings.Contains(request.Input, "Resume elements:") {
			t.Error("expected only job details in the prompt")
		}
		result := `{"requirements":"Build APIs","role":"Backend\nDeveloper","job_type":"internship","f1_acceptance":"unknown"}`
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}]}`, result)
	}))
	defer server.Close()
	client, err := NewDeepseekClient(server.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.GetJobDetails(t.Context(), "Developer Intern", "Build APIs")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || got.Requirements != "Build APIs" || got.Role != "Backend Developer" || got.JobType != "internship" || got.F1Acceptance != "unknown" {
		t.Fatalf("got %+v after %d calls", got, calls.Load())
	}
}
