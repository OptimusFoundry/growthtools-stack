package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	platformdb "meerkat/platform/db"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
)

// captureResultNotSavedReason is shown on the page, so it holds no internal error text.
const captureResultNotSavedReason = "the capture result could not be saved; start the capture again"

// DraftGenerateEvent is the github.draft.generate message body.
type DraftGenerateEvent struct {
	CommitID uuid.UUID `json:"commit_id"`
}

// Validate refuses a nil commit_id.
func (e DraftGenerateEvent) Validate() error {
	if e.CommitID == uuid.Nil {
		return errors.New("commit_id is nil")
	}
	return nil
}

// BlogGenerateEvent is the github.blog.generate message body.
type BlogGenerateEvent struct {
	CommitID uuid.UUID `json:"commit_id"`
}

// Validate refuses a nil commit_id.
func (e BlogGenerateEvent) Validate() error {
	if e.CommitID == uuid.Nil {
		return errors.New("commit_id is nil")
	}
	return nil
}

// ShowcaseDraftGenerateEvent is the showcase.draft.generate message body.
type ShowcaseDraftGenerateEvent struct {
	JobID uuid.UUID `json:"job_id"`
}

// Validate refuses a nil job_id.
func (e ShowcaseDraftGenerateEvent) Validate() error {
	if e.JobID == uuid.Nil {
		return errors.New("job_id is nil")
	}
	return nil
}

// CaptureUpload mirrors the capture-worker's upload entry in its result
// message. Keep in sync with capture-worker/kafka.ts.
type CaptureUpload struct {
	Key string `json:"key"`
	URL string `json:"url,omitempty"`
}

// CaptureResultMessage is the capture result body.
type CaptureResultMessage struct {
	CommitID   uuid.UUID       `json:"commit_id"`
	RequestID  string          `json:"request_id,omitempty"`
	SHA        string          `json:"sha"`
	Success    bool            `json:"success"`
	StepCount  int             `json:"step_count,omitempty"`
	CaptureDir string          `json:"capture_dir,omitempty"`
	Uploaded   []CaptureUpload `json:"uploaded,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// Validate refuses a nil commit_id.
func (m CaptureResultMessage) Validate() error {
	if m.CommitID == uuid.Nil {
		return errors.New("commit_id is nil")
	}
	return nil
}

// CaptureResultStore is the slice of the store the worker needs.
type CaptureResultStore interface {
	BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error)
	UpdateGitHubCommitCapture(ctx context.Context, commitID uuid.UUID, captureOutput json.RawMessage) error
	UpdateShowcaseJobCapture(ctx context.Context, jobID uuid.UUID, captureOutput json.RawMessage) error
	UpdateShowcaseJobFailed(ctx context.Context, jobID uuid.UUID, errMsg string) error
	GetGitHubCommitForDraft(ctx context.Context, commitID uuid.UUID) (store.GitHubCommitForDraft, error)
	GetShowcaseJobForDraft(ctx context.Context, jobID uuid.UUID) (store.ShowcaseJobForDraft, error)
}

// CaptureResultWorker processes capture results and persists the capture output (or the
// failure marker) onto the originating github_commits or showcase_jobs row. On success it
// writes the generate events in the same transaction.
type CaptureResultWorker struct {
	store  CaptureResultStore
	writer OutboxWriter
	logger *observability.Logger
}

// NewCaptureResultWorker creates the capture result processor.
func NewCaptureResultWorker(captureStore CaptureResultStore, writer OutboxWriter, logger *observability.Logger) *CaptureResultWorker {
	return &CaptureResultWorker{store: captureStore, writer: writer, logger: logger}
}

// Process handles one capture result envelope.
func (w *CaptureResultWorker) Process(ctx context.Context, msg kafka.EventMessage) error {
	result, err := consume.DecodeData[CaptureResultMessage](msg)
	if err != nil {
		return err
	}

	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "github.capture.result"},
		observability.Field{Key: "commit_id", Value: result.CommitID.String()},
		observability.Field{Key: "sha", Value: result.SHA},
		observability.Field{Key: "success", Value: result.Success},
	)

	raw, err := json.Marshal(captureOutput(result))
	if err != nil {
		return fmt.Errorf("failed to marshal capture_output: %w", err)
	}

	if err := w.saveCapture(ctx, result, raw); err != nil {
		w.logger.Error(ctx, "failed to persist capture result", err)
		return err
	}
	return nil
}

// captureOutput builds the capture_output payload. It keeps the shape that the web page parses.
func captureOutput(result CaptureResultMessage) any {
	if result.Success {
		return map[string]any{
			"commit":     result.SHA,
			"captureDir": result.CaptureDir,
			"stepCount":  result.StepCount,
			"uploaded":   result.Uploaded,
		}
	}
	errMsg := result.Error
	if errMsg == "" {
		errMsg = "capture-worker reported failure without detail"
	}
	// Salvaged artifacts let the commit page link to them for debugging a failed run.
	failurePayload := map[string]any{"error": errMsg}
	if len(result.Uploaded) > 0 {
		failurePayload["uploaded"] = result.Uploaded
	}
	if result.CaptureDir != "" {
		failurePayload["captureDir"] = result.CaptureDir
	}
	return failurePayload
}

// saveCapture writes the capture result onto its commit or showcase job row, and on success the
// generate events, in one transaction.
func (w *CaptureResultWorker) saveCapture(ctx context.Context, result CaptureResultMessage, raw json.RawMessage) error {
	txCtx, tx, err := w.store.BeginTx(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	err = w.store.UpdateGitHubCommitCapture(txCtx, result.CommitID, raw)
	switch {
	case err == nil:
		if result.Success {
			commit, err := w.store.GetGitHubCommitForDraft(txCtx, result.CommitID)
			if err != nil {
				return fmt.Errorf("load commit owner: %w", err)
			}
			err = w.writer.Insert(txCtx,
				outbox.Event{
					AccountID: commit.AccountID,
					Topic:     topics.GitHubDraftGenerate,
					Type:      "github.draft.generate",
					Key:       result.CommitID.String(),
					Payload:   DraftGenerateEvent{CommitID: result.CommitID},
				},
				outbox.Event{
					AccountID: commit.AccountID,
					Topic:     topics.GitHubBlogGenerate,
					Type:      "github.blog.generate",
					Key:       result.CommitID.String(),
					Payload:   BlogGenerateEvent{CommitID: result.CommitID},
				},
			)
			if err != nil {
				return fmt.Errorf("insert generate events: %w", err)
			}
		}
	case errors.Is(err, store.ErrNotFound):
		found, err := w.saveShowcaseCapture(txCtx, result, raw)
		if err != nil {
			return err
		}
		if !found {
			w.logger.Warn(ctx, "capture result matched neither github_commits nor showcase_jobs")
			return nil
		}
	default:
		return fmt.Errorf("update commit capture: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit capture: %w", err)
	}
	return nil
}

// saveShowcaseCapture handles a result whose ID is a showcase job. It returns false when no job
// matches.
func (w *CaptureResultWorker) saveShowcaseCapture(ctx context.Context, result CaptureResultMessage, raw json.RawMessage) (bool, error) {
	err := w.store.UpdateShowcaseJobCapture(ctx, result.CommitID, raw)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("update showcase job capture: %w", err)
	}

	if !result.Success {
		if err := w.store.UpdateShowcaseJobFailed(ctx, result.CommitID, result.Error); err != nil {
			return false, fmt.Errorf("mark showcase job failed: %w", err)
		}
		return true, nil
	}
	job, err := w.store.GetShowcaseJobForDraft(ctx, result.CommitID)
	if err != nil {
		return false, fmt.Errorf("load showcase job owner: %w", err)
	}
	err = w.writer.Insert(ctx, outbox.Event{
		AccountID: job.AccountID,
		Topic:     topics.ShowcaseDraftGenerate,
		Type:      "showcase.draft.generate",
		Key:       result.CommitID.String(),
		Payload:   ShowcaseDraftGenerateEvent{JobID: result.CommitID},
	})
	if err != nil {
		return false, fmt.Errorf("insert showcase.draft.generate event: %w", err)
	}
	return true, nil
}

// OnExhausted marks the commit or the showcase job failed after the retry wrapper gives up.
func (w *CaptureResultWorker) OnExhausted(ctx context.Context, msg kafka.EventMessage, cause error) {
	result, err := consume.DecodeData[CaptureResultMessage](msg)
	if err != nil {
		w.logger.Error(observability.WithFields(ctx, observability.Field{Key: "event_id", Value: msg.ID}),
			"capture result exhausted and its ID could not be read", err)
		return
	}
	ctx = observability.WithFields(ctx,
		observability.Field{Key: "event_type", Value: "github.capture.result"},
		observability.Field{Key: "commit_id", Value: result.CommitID.String()},
		observability.Field{Key: "event_id", Value: msg.ID},
	)

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	reason, err := json.Marshal(map[string]string{"error": captureResultNotSavedReason})
	if err != nil {
		w.logger.Error(ctx, "failed to marshal capture failure reason", err)
		return
	}
	err = w.store.UpdateGitHubCommitCapture(writeCtx, result.CommitID, reason)
	if errors.Is(err, store.ErrNotFound) {
		err = w.store.UpdateShowcaseJobFailed(writeCtx, result.CommitID, captureResultNotSavedReason)
	}
	if err != nil {
		w.logger.Error(ctx, fmt.Sprintf("failed to mark capture %s failed after retries were used up", result.CommitID), err)
	}
}

// Name reports the worker name for the manager's log lines.
func (w *CaptureResultWorker) Name() string {
	return "github-capture-result-worker"
}
