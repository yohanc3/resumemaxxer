package deepseek

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/openai/openai-go/v3" // imported as openai
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
	"github.com/prometheus/client_golang/prometheus"
	llm "github.com/yohanc3/resumemaxxer/internal/llm"
	"github.com/yohanc3/resumemaxxer/internal/metrics"
)

type DeepseekClient struct {
	client                                openai.Client
	llmResumeElementsFormatSchema         map[string]any
	jobDetailsSchema                      map[string]any
	llmTailoredResumeElementsFormatSchema map[string]any
}

func NewDeepseekClient(baseURL string, apiKey string) (*DeepseekClient, error) {
	resumeElementsJSONSchema, err := llm.GenerateSchema[llm.ResumeElements]()
	if err != nil {
		return nil, fmt.Errorf(
			"error when generating resume elements schema at deepseek client. %w",
			err,
		)
	}
	tailoredResumeElementsFormatSchema, err := llm.GenerateSchema[llm.TailoredResumeElements]()
	if err != nil {
		return nil, fmt.Errorf(
			"error when generating resume elements schema at deepseek client. %w",
			err,
		)
	}

	jobDetailsSchema, err := llm.GenerateSchema[llm.JobDetails]()
	if err != nil {
		return nil, fmt.Errorf("generate job details schema: %w", err)
	}

	return &DeepseekClient{
		jobDetailsSchema: jobDetailsSchema,
		client: openai.NewClient(
			option.WithAPIKey(apiKey),
			option.WithBaseURL(baseURL),
		),
		llmResumeElementsFormatSchema:         resumeElementsJSONSchema,
		llmTailoredResumeElementsFormatSchema: tailoredResumeElementsFormatSchema,
	}, nil
}

// Record usage before decoding the model's text. Invalid JSON still costs tokens.
func recordUsage(resp *responses.Response, tokens *prometheus.CounterVec, cost prometheus.Counter) {
	cached := resp.Usage.InputTokensDetails.CachedTokens
	input := resp.Usage.InputTokens - cached
	output := resp.Usage.OutputTokens

	// Prometheus counters reject negative increments. Ignore malformed usage.
	if input < 0 || cached < 0 || output < 0 {
		return
	}

	tokens.WithLabelValues("input").Add(float64(input))
	tokens.WithLabelValues("cached").Add(float64(cached))
	tokens.WithLabelValues("output").Add(float64(output))

	created := time.Unix(int64(resp.CreatedAt), 0).UTC()
	cost.Add(flashCostUSD(created, input, cached, output))
}

func flashCostUSD(created time.Time, input, cached, output int64) float64 {
	// DeepSeek Flash off-peak USD per million tokens. Weekday peak rates
	// double, except on Chinese public holidays (not modeled here).
	// https://api-docs.deepseek.com/quick_start/pricing/
	cost := (float64(input)*0.15 + float64(cached)*0.003 + float64(output)*0.60) / 1_000_000
	weekday := created.Weekday() != time.Saturday && created.Weekday() != time.Sunday
	hour := created.Hour()
	if weekday && ((hour >= 1 && hour < 4) || (hour >= 6 && hour < 10)) {
		cost *= 2
	}
	return cost
}

func resumeJSON(output string) []byte {
	output = strings.TrimSpace(output)
	if strings.HasPrefix(output, "```") && strings.HasSuffix(output, "```") {
		output = strings.TrimPrefix(output, "```")
		output = strings.TrimPrefix(output, "json")
		output = strings.TrimSuffix(output, "```")
	}
	return []byte(output)
}

func (d *DeepseekClient) GetJobDetails(ctx context.Context, title, description string) (llm.JobDetails, error) {
	var details llm.JobDetails
	resp, err := d.client.Responses.New(ctx, responses.ResponseNewParams{
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String(llm.JOB_DETAILS_PROMPT + "\nTitle: " + title + "\nDescription: " + description),
		},
		Model:     "deepseek-flash",
		Reasoning: shared.ReasoningParam{Effort: shared.ReasoningEffortNone},
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name:   "job_details",
					Schema: d.jobDetailsSchema,
				},
			},
		},
	}, option.WithMaxRetries(0))
	if err != nil {
		return details, fmt.Errorf("request job details: %w", err)
	}
	recordUsage(resp, metrics.DelegatorLLMTokensTotal, metrics.DelegatorLLMCostUSDTotal)
	if err := json.Unmarshal(resumeJSON(resp.OutputText()), &details); err != nil {
		return details, fmt.Errorf("decode job details: %w", err)
	}

	details.Role = strings.Join(strings.Fields(details.Role), " ")
	if details.Role == "" {
		details.Role = strings.Join(strings.Fields(title), " ")
	}
	if details.Role == "" {
		return details, fmt.Errorf("missing job role")
	}
	if details.JobType != "internship" && details.JobType != "new_grad" {
		details.JobType = "unknown"
	}
	if details.F1Acceptance != "accepted" && details.F1Acceptance != "excluded" {
		details.F1Acceptance = "unknown"
	}
	return details, nil
}

func (d *DeepseekClient) CreateResumeElements(
	ctx context.Context,
	originalResumeElements *llm.ResumeElements,
	jobDescription, category string,
	preferences []string,
) (*llm.TailoredResumeElements, error) {

	resumeText, err := json.Marshal(originalResumeElements)
	if err != nil {
		return nil, err
	}

	resp, err := d.client.Responses.New(ctx, responses.ResponseNewParams{
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String(
				llm.RESUME_GENERATION_PROMPT +
					"\nJob category: " + category +
					"\nSelected categories: " + strings.Join(preferences, ", ") +
					"\nResume elements: " + string(resumeText) +
					"\nJob description: " + jobDescription,
			),
		},
		Model:     "deepseek-flash",
		Reasoning: shared.ReasoningParam{Effort: shared.ReasoningEffortNone},
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name: "new_resume_bulletpoints_and_skills",
					Description: openai.String(`
					Job match level and tailored resume elements:
						- Experiences (company name, title, start date, end date, location, bulletpoints) 
						- Projects (project name, role, bulletpoints)
						- Bulletpoint - used in experiences and projects: (TextSegments) 
						- TextSegment: - used in bulletpoints to mark individual segments as: 
						  bold, having a tilde or percentage, and whether the entire segment is an ampersand
					`),
					Schema: d.llmTailoredResumeElementsFormatSchema,
				},
			},
		},
	})

	if err != nil {
		return nil, fmt.Errorf("error when calling AI to parse resume elements: %w", err)
	}

	recordUsage(resp, metrics.DelegatorLLMTokensTotal, metrics.DelegatorLLMCostUSDTotal)

	var tailoredResumeElements llm.TailoredResumeElements

	if err := json.Unmarshal(resumeJSON(resp.OutputText()), &tailoredResumeElements); err != nil {
		return nil, fmt.Errorf(
			"error when unmarshaling AI parsed resume elements response: %w",
			err,
		)
	}

	switch tailoredResumeElements.MatchLevel {
	case "Limited match", "Fair match", "Good match", "Strong match":
		return &tailoredResumeElements, nil
	default:
		return nil, fmt.Errorf("missing or invalid job match level")
	}
}

func (d *DeepseekClient) GetResumeElements(
	ctx context.Context,
	resume string,
	prompt string,
) (*llm.ResumeElements, error) {

	resp, err := d.client.Responses.New(ctx, responses.ResponseNewParams{
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String(prompt + "\n\nResume text:\n" + resume),
		},
		Model:     "deepseek-flash",
		Reasoning: shared.ReasoningParam{Effort: shared.ReasoningEffortNone},
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name: "extracted_resume_elements",
					Description: openai.String(`
					Elements from a resume such as:
						- Header (first name, last name, email, phone number, linkedin link, github link, relevant coursework,
									 and leadership activities),
						- Education (school, school location, degree type, degree,
									 expected graduation in [month], [year] format, GPA (optional, may not exist))
						- Experiences (company name, title, start date, end date, location, bulletpoints) 
						- Projects (project name, role, bulletpoints)
						- Bulletpoint - used in experiences and projects:  (TextSegments) 
						- TextSegment: - used in bulletpoints to mark bulletpoints text bolded (text, bold?)
					`),
					Schema: d.llmResumeElementsFormatSchema,
				},
			},
		},
	})

	if err != nil {
		return nil, fmt.Errorf("error when calling AI to parse resume elements: %w", err)
	}

	recordUsage(resp, metrics.TelegramLLMTokensTotal, metrics.TelegramLLMCostUSDTotal)

	var resumeElements llm.ResumeElements

	if err := json.Unmarshal(resumeJSON(resp.OutputText()), &resumeElements); err != nil {
		return nil, fmt.Errorf(
			"error when unmarshaling AI parsed resume elements response: %w",
			err,
		)
	}

	return &resumeElements, nil
}
