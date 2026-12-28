package deepseek

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yohanc3/resumemaxxer/internal/llm"
)

func TestJobMatch(t *testing.T) {
	for _, tc := range []struct {
		response string
		want     string
	}{
		{`{"match_level":"Limited match"}`, ""},
		{`{"match_level":"Low match"}`, "Low match"},
		{`{"match_level":"Fair match"}`, "Fair match"},
		{`{"match_level":"Good match"}`, "Good match"},
		{`{"match_level":"Strong match"}`, "Strong match"},
		{`{}`, ""},
		{`{"match_level":91}`, ""},
		{`{"match_level":"Excellent"}`, ""},
	} {
		t.Run(tc.response, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var request struct {
					Input string
					Text json.RawMessage
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				for _, field := range []string{"match_level", "Experience", "Projects", "Skills"} {
					if !strings.Contains(string(request.Text), field) {
						t.Errorf("combined schema missing %s", field)
					}
				}
				for _, input := range []string{"Job category: Software", "Selected categories: Software, Hardware", "Build APIs", "Go project"} {
					if !strings.Contains(request.Input, input) {
						t.Errorf("missing %q in tailoring prompt", input)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}]}`, tc.response)
			}))
			defer server.Close()
			client, err := NewDeepseekClient(server.URL, "test")
			if err != nil {
				t.Fatal(err)
			}
			resume := &llm.ResumeElements{Skills: map[string][]string{"Projects": {"Go project"}}}
			got, err := client.CreateResumeElements(t.Context(), resume, "Build APIs", "Software", []string{"Software", "Hardware"}, "")
			if calls.Load() != 1 {
				t.Fatalf("got %d calls, want one", calls.Load())
			}
			if tc.want == "" {
				if err == nil {
					t.Fatal("accepted invalid match")
				}
				return
			}
			if err != nil || got.MatchLevel != tc.want {
				t.Fatalf("got %v, error %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestScreenMatch(t *testing.T) {
	for _, tc := range []struct{ digit, level string }{
		{"1", "Low match"}, {"2", "Fair match"}, {"3", "Good match"}, {"4", "Strong match"}, {"5", ""}, {"", ""}, {"3 because", ""},
	} {
		t.Run(tc.digit, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Input     string
					Reasoning struct{ Effort string }
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if request.Reasoning.Effort != "none" || !strings.Contains(request.Input, "Go projects") ||
					!strings.Contains(request.Input, "Software") || !strings.Contains(request.Input, "Build APIs") ||
					strings.Index(request.Input, "Go projects") > strings.Index(request.Input, "Build APIs") {
					t.Error("unexpected screening request")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}]}`, tc.digit)
			}))
			defer server.Close()
			client, err := NewDeepseekClient(server.URL, "test")
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.ScreenMatch(t.Context(), "Go projects", "Software", "Build APIs")
			if got != tc.level || (err != nil) != (tc.level == "") {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestTailoringAfterScreen(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input string
			Text  json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if strings.Contains(request.Input, llm.MATCH_PROMPT) || strings.Contains(string(request.Text), "match_level") {
			t.Error("asked the model to score again")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"{\"Skills\":{\"Languages\":[\"Go\"]}}"}]}]}`)
	}))
	defer server.Close()
	client, err := NewDeepseekClient(server.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.CreateResumeElements(t.Context(), &llm.ResumeElements{}, "Build APIs", "Software", nil, "Good match")
	if err != nil || got.MatchLevel != "Good match" || len(got.Skills["Languages"]) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
