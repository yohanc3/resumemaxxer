package jobpostingdescriptionfetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Supply a local sample to exercise the real browser without starting the queue or LLM workers.
func TestLiveSample(t *testing.T) {
	file := os.Getenv("JOB_SAMPLE")
	if file == "" {
		t.Skip("set JOB_SAMPLE to a JSON array of postings with url fields")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct{ URL string }
	if err = json.Unmarshal(raw, &jobs); err != nil {
		t.Fatal(err)
	}
	s, err := NewScraper()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out := os.Getenv("JOB_SAMPLE_OUTPUT")
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, job := range jobs {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			d, err := s.Description(ctx, job.URL)
			if err != nil {
				t.Logf("%d failed: %v", i, err)
				return
			}
			if out != "" {
				data, err := json.MarshalIndent(d, "", "  ")
				if err == nil {
					err = os.WriteFile(filepath.Join(out, fmt.Sprintf("%d.json", i)), data, 0600)
				}
				if err != nil {
					t.Error(err)
				}
			}
			t.Logf("%d %s %d", i, d.Source, len(d.Text()))
		})
	}
	wg.Wait()
}
