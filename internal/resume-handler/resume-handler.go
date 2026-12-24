package resumehandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	jobposting "github.com/yohanc3/resumemaxxer/internal/job_posting"
	"github.com/yohanc3/resumemaxxer/internal/llm"
	resumecompiler "github.com/yohanc3/resumemaxxer/internal/resume-compiler"
	objectstorage "github.com/yohanc3/resumemaxxer/internal/storage/objectStorage"
)

type ResumeHandler struct {
	db            *sql.DB
	objectStorage objectstorage.ObjectStorage
	resumeLLM     llm.ResumeLLM
	resumeCompiler *resumecompiler.ResumeCompiler
}

func NewResumeHandler(
	db *sql.DB,
	objectStorage objectstorage.ObjectStorage,
	llm llm.ResumeLLM,
	resumeCompiler *resumecompiler.ResumeCompiler,
) *ResumeHandler {
	return &ResumeHandler{db: db, objectStorage: objectStorage, resumeLLM: llm, resumeCompiler: resumeCompiler}
}

func (r *ResumeHandler) CreateResume(ctx context.Context, queuejob *jobposting.QueueJob) ([]byte, string, error) {
	var savedResume []byte
	if err := r.db.QueryRowContext(ctx, `
		SELECT generated_resume FROM resume_generation_queue WHERE id = $1
	`, queuejob.ID).Scan(&savedResume); err != nil {
		return nil, "", fmt.Errorf("load generated resume: %w", err)
	}
	if savedResume != nil {
		var resumeElements llm.ResumeElements
		if err := json.Unmarshal(savedResume, &resumeElements); err != nil {
			return nil, "", fmt.Errorf("decode generated resume: %w", err)
		}
		return r.resumeCompiler.CompileResume(ctx, &resumeElements, queuejob)
	}

	row := r.db.QueryRowContext(ctx, `
		SELECT parsed_resume
		FROM parsed_resumes
		WHERE subscriber_id = $1
		`,
		queuejob.SubscriberID)

	parsedResume := &llm.ResumeElements{}

	var parsedResumeBytes []byte

	err := row.Scan(&parsedResumeBytes)
	if err != nil {
		return nil, "", err
	}

	err = json.Unmarshal(parsedResumeBytes, parsedResume)
	if err != nil {
		return nil, "", err
	}

	tailored, err := r.resumeLLM.CreateResumeElements(
		ctx,
		parsedResume,
		queuejob.JobPostingDescription,
		queuejob.Category,
		queuejob.Preferences,
	)
	if err != nil {
		return nil, "", err
	}

	parsedResume.Experience = tailored.Experience
	parsedResume.Projects = tailored.Projects
	parsedResume.Skills = tailored.Skills
	generatedResume, err := json.Marshal(parsedResume)
	if err != nil {
		return nil, "", fmt.Errorf("encode generated resume: %w", err)
	}
	var savedJobID string
	if err := r.db.QueryRowContext(ctx, `
		UPDATE resume_generation_queue
		SET generated_resume = $2::jsonb, match_level = $3
		WHERE id = $1
		RETURNING id
	`, queuejob.ID, string(generatedResume), tailored.MatchLevel).Scan(&savedJobID); err != nil {
		return nil, "", fmt.Errorf("save generated resume: %w", err)
	}

	return r.resumeCompiler.CompileResume(ctx, parsedResume, queuejob)
}

func (r *ResumeHandler) ParseResume(
	ctx context.Context,
	fileBytes []byte,
) (*llm.ResumeElements, error) {

	resumeText, github, linkedin, err := extractResumePDF(fileBytes)
	if err != nil {
		return nil, err
	}
	elements, err := r.resumeLLM.GetResumeElements(ctx, resumeText, llm.RESUME_EXTRACTION_PROMPT)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(elements.Header.GithubLink) == "" {
		elements.Header.GithubLink = github
	}
	if strings.TrimSpace(elements.Header.LinkedinLink) == "" {
		elements.Header.LinkedinLink = linkedin
	}
	return elements, nil
}
