package resumehandler

import (
	"context"
	"database/sql"
	"encoding/json"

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

	newResumeElements, err := r.resumeLLM.CreateResumeElements(
		ctx,
		parsedResume,
		queuejob.JobPostingDescription,
		)
	if err != nil {
		return nil, "", err 
	}

	compiledResumeBytes, latex, err := r.resumeCompiler.CompileResume(ctx, newResumeElements, queuejob)
	if err != nil {
		return nil, "", err
	}

	return compiledResumeBytes, latex, nil
}

func (r *ResumeHandler) ParseResume(
	ctx context.Context,
	fileBytes []byte,
) (*llm.ResumeElements, error) {

	resumeText, err := ExtractPDFText(fileBytes)
	if err != nil {
		return nil, err
	}
	elements, err := r.resumeLLM.GetResumeElements(ctx, resumeText, llm.RESUME_EXTRACTION_PROMPT)
	if err != nil {
		return nil, err
	}

	return elements, nil

}
