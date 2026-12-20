package deepseek

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3" // imported as openai
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
	llm "github.com/yohanc3/resumemaxxer/internal/llm"
)

type DeepseekClient struct {
	client                                openai.Client
	llmResumeElementsFormatSchema         map[string]any
	llmNewResumeElementsFormatSchema      map[string]any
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

	return &DeepseekClient{
		client: openai.NewClient(
			option.WithAPIKey(apiKey),
			option.WithBaseURL(baseURL),
		),
		llmResumeElementsFormatSchema:         resumeElementsJSONSchema,
		llmTailoredResumeElementsFormatSchema: tailoredResumeElementsFormatSchema,
	}, nil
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

func (d *DeepseekClient) CreateResumeElements(
	ctx context.Context,
	originalResumeElements *llm.ResumeElements,
	jobDescription string,
) (*llm.ResumeElements, error) {

	resumeText, err := json.Marshal(originalResumeElements)
	if err != nil {
		return nil, err
	}

	resp, err := d.client.Responses.New(ctx, responses.ResponseNewParams{
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String(
				llm.RESUME_GENERATION_PROMPT + "\n\nResume elements:\n" + string(
					resumeText,
				) + "\n\nJob Description: " + jobDescription,
			),
		},
		Model:     "deepseek-flash",
		Reasoning: shared.ReasoningParam{Effort: shared.ReasoningEffortNone},
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name: "new_resume_bulletpoints_and_skills",
					Description: openai.String(`
					Bulletpoint elements from a resume such as:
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

	var tailoredResumeElements llm.TailoredResumeElements

	if err := json.Unmarshal(resumeJSON(resp.OutputText()), &tailoredResumeElements); err != nil {
		return nil, fmt.Errorf(
			"error when unmarshaling AI parsed resume elements response: %w",
			err,
		)
	}

	newResumeElements := &llm.ResumeElements{
		Header:     originalResumeElements.Header,
		Education:  originalResumeElements.Education,
		Experience: tailoredResumeElements.Experience,
		Projects:   tailoredResumeElements.Projects,
		Skills:     tailoredResumeElements.Skills,
	}

	return newResumeElements, nil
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

	var resumeElements llm.ResumeElements

	if err := json.Unmarshal(resumeJSON(resp.OutputText()), &resumeElements); err != nil {
		return nil, fmt.Errorf(
			"error when unmarshaling AI parsed resume elements response: %w",
			err,
		)
	}

	return &resumeElements, nil
}
