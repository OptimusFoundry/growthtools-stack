package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	platformdb "meerkat/platform/db"
	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers/consume"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

const wantCaptureNotSavedReason = "the capture result could not be saved; start the capture again"

// captureWrite records one write of the capture store.
type captureWrite struct {
	id      uuid.UUID
	payload json.RawMessage
	errMsg  string
}

// mockCaptureStore is a hand-rolled stub for CaptureResultStore that records each write.
type mockCaptureStore struct {
	beginTx                 func(ctx context.Context) (context.Context, *platformdb.Tx, error)
	updateFn                func(ctx context.Context, commitID uuid.UUID, captureOutput json.RawMessage) error
	updateShowcaseCaptureFn func(ctx context.Context, jobID uuid.UUID, captureOutput json.RawMessage) error
	updateShowcaseFailedFn  func(ctx context.Context, jobID uuid.UUID, errMsg string) error
	getCommitFn             func(ctx context.Context, commitID uuid.UUID) (store.GitHubCommitForDraft, error)
	getJobFn                func(ctx context.Context, jobID uuid.UUID) (store.ShowcaseJobForDraft, error)

	commitWrites       []captureWrite
	showcaseWrites     []captureWrite
	showcaseFailWrites []captureWrite
	beginCalls         int
}

func (m *mockCaptureStore) BeginTx(ctx context.Context) (context.Context, *platformdb.Tx, error) {
	m.beginCalls++
	if m.beginTx != nil {
		return m.beginTx(ctx)
	}
	return beginTxOrDefault(ctx, nil)
}

func (m *mockCaptureStore) UpdateGitHubCommitCapture(ctx context.Context, commitID uuid.UUID, captureOutput json.RawMessage) error {
	m.commitWrites = append(m.commitWrites, captureWrite{id: commitID, payload: captureOutput})
	if m.updateFn != nil {
		return m.updateFn(ctx, commitID, captureOutput)
	}
	return nil
}

func (m *mockCaptureStore) UpdateShowcaseJobCapture(ctx context.Context, jobID uuid.UUID, captureOutput json.RawMessage) error {
	m.showcaseWrites = append(m.showcaseWrites, captureWrite{id: jobID, payload: captureOutput})
	if m.updateShowcaseCaptureFn != nil {
		return m.updateShowcaseCaptureFn(ctx, jobID, captureOutput)
	}
	return nil
}

func (m *mockCaptureStore) UpdateShowcaseJobFailed(ctx context.Context, jobID uuid.UUID, errMsg string) error {
	m.showcaseFailWrites = append(m.showcaseFailWrites, captureWrite{id: jobID, errMsg: errMsg})
	if m.updateShowcaseFailedFn != nil {
		return m.updateShowcaseFailedFn(ctx, jobID, errMsg)
	}
	return nil
}

func (m *mockCaptureStore) GetGitHubCommitForDraft(ctx context.Context, commitID uuid.UUID) (store.GitHubCommitForDraft, error) {
	if m.getCommitFn != nil {
		return m.getCommitFn(ctx, commitID)
	}
	return store.GitHubCommitForDraft{ID: commitID}, nil
}

func (m *mockCaptureStore) GetShowcaseJobForDraft(ctx context.Context, jobID uuid.UUID) (store.ShowcaseJobForDraft, error) {
	if m.getJobFn != nil {
		return m.getJobFn(ctx, jobID)
	}
	return store.ShowcaseJobForDraft{ID: jobID}, nil
}

var _ CaptureResultStore = (*mockCaptureStore)(nil)

// captureRun holds one CaptureResultWorker with the doubles that a case checks afterwards.
type captureRun struct {
	store     *mockCaptureStore
	writer    *mockOutboxWriter
	txCounter *fakeTx
	worker    *CaptureResultWorker
	ownerID   uuid.UUID
}

func newCaptureRun() *captureRun {
	run := &captureRun{
		store:     &mockCaptureStore{},
		writer:    &mockOutboxWriter{},
		txCounter: &fakeTx{},
		ownerID:   uuid.New(),
	}
	run.store.beginTx = run.txCounter.begin
	run.store.getCommitFn = func(_ context.Context, commitID uuid.UUID) (store.GitHubCommitForDraft, error) {
		return store.GitHubCommitForDraft{ID: commitID, AccountID: run.ownerID}, nil
	}
	run.store.getJobFn = func(_ context.Context, jobID uuid.UUID) (store.ShowcaseJobForDraft, error) {
		return store.ShowcaseJobForDraft{ID: jobID, AccountID: run.ownerID}, nil
	}
	run.worker = NewCaptureResultWorker(run.store, run.writer, observability.NewLogger())
	return run
}

func captureEnvelope(t *testing.T, msg CaptureResultMessage) kafka.EventMessage {
	t.Helper()
	return envelopeOf(t, "github.capture.result", uuid.New(), msg)
}

func successResult(id uuid.UUID) CaptureResultMessage {
	return CaptureResultMessage{
		CommitID:   id,
		SHA:        "abc123",
		Success:    true,
		StepCount:  3,
		CaptureDir: "captures/abc",
		Uploaded:   []CaptureUpload{{Key: "captures/abc/demo.mp4", URL: "https://s3.example.com/demo.mp4"}},
	}
}

func failureResult(id uuid.UUID, reason string) CaptureResultMessage {
	return CaptureResultMessage{CommitID: id, SHA: "abc123", Success: false, Error: reason}
}

func TestCaptureResultWorker_Process_CommitSuccess(t *testing.T) {
	t.Parallel()

	commitID := uuid.New()

	tests := []struct {
		name string
	}{
		{name: "success saves the capture and writes the draft and blog events in one commit"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, successResult(commitID)))

			require.NoError(t, err)
			require.Len(t, run.store.commitWrites, 1)
			assert.Equal(t, commitID, run.store.commitWrites[0].id)
			saved := map[string]any{}
			require.NoError(t, json.Unmarshal(run.store.commitWrites[0].payload, &saved))
			assert.Contains(t, saved, "uploaded")
			assert.Empty(t, run.store.showcaseWrites)

			require.Len(t, run.writer.events, 2)
			wantTopics := []string{topics.GitHubDraftGenerate, topics.GitHubBlogGenerate}
			wantTypes := []string{"github.draft.generate", "github.blog.generate"}
			for i, event := range run.writer.events {
				assert.Equal(t, wantTopics[i], event.Topic)
				assert.Equal(t, wantTypes[i], event.Type)
				assert.Equal(t, commitID.String(), event.Key)
				assert.Equal(t, run.ownerID, event.AccountID, "the account comes from the commit row")
				assert.Equal(t, commitID.String(), payloadOf(t, event)["commit_id"])
			}
			assert.Equal(t, 1, run.writer.insertCalls, "one Insert call for both events")
			assert.Equal(t, int32(1), run.txCounter.commits.Load())
			assert.Equal(t, int32(0), run.txCounter.rollbacks.Load())
		})
	}
}

func TestCaptureResultWorker_Process_ShowcaseSuccess(t *testing.T) {
	t.Parallel()

	jobID := uuid.New()

	tests := []struct {
		name string
	}{
		{name: "a commit miss falls through to the job and writes one showcase event"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, successResult(jobID)))

			require.NoError(t, err)
			require.Len(t, run.store.showcaseWrites, 1)
			assert.Equal(t, jobID, run.store.showcaseWrites[0].id)
			assert.Empty(t, run.store.showcaseFailWrites)
			require.Len(t, run.writer.events, 1)
			event := run.writer.events[0]
			assert.Equal(t, topics.ShowcaseDraftGenerate, event.Topic)
			assert.Equal(t, "showcase.draft.generate", event.Type)
			assert.Equal(t, jobID.String(), event.Key)
			assert.Equal(t, run.ownerID, event.AccountID)
			assert.Equal(t, jobID.String(), payloadOf(t, event)["job_id"])
			assert.Equal(t, int32(1), run.txCounter.commits.Load())
			assert.Equal(t, int32(0), run.txCounter.rollbacks.Load())
		})
	}
}

func TestCaptureResultWorker_Process_ShowcaseFailure(t *testing.T) {
	t.Parallel()

	jobID := uuid.New()

	tests := []struct {
		name string
	}{
		{name: "a failed showcase capture saves the payload and the failed marker in one commit with no event"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, failureResult(jobID, "screenshot step failed")))

			require.NoError(t, err)
			require.Len(t, run.store.showcaseWrites, 1)
			require.Len(t, run.store.showcaseFailWrites, 1)
			assert.Equal(t, jobID, run.store.showcaseFailWrites[0].id)
			assert.Equal(t, "screenshot step failed", run.store.showcaseFailWrites[0].errMsg)
			assert.Empty(t, run.writer.events)
			assert.Equal(t, 0, run.writer.insertCalls)
			assert.Equal(t, int32(1), run.txCounter.commits.Load())
			assert.Equal(t, int32(0), run.txCounter.rollbacks.Load())
		})
	}
}

func TestCaptureResultWorker_Process_CommitFailure(t *testing.T) {
	t.Parallel()

	commitID := uuid.New()

	tests := []struct {
		name       string
		reason     string
		wantReason string
	}{
		{name: "a failed capture saves the error payload and sends no event", reason: "headless chrome crashed", wantReason: "headless chrome crashed"},
		{name: "a failed capture without text saves the default reason", reason: "", wantReason: "capture-worker reported failure without detail"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, failureResult(commitID, tt.reason)))

			require.NoError(t, err)
			require.Len(t, run.store.commitWrites, 1)
			saved := map[string]any{}
			require.NoError(t, json.Unmarshal(run.store.commitWrites[0].payload, &saved))
			errText, _ := saved["error"].(string)
			assert.Contains(t, errText, tt.wantReason)
			assert.Empty(t, run.writer.events)
			assert.Equal(t, 0, run.writer.insertCalls)
			assert.Equal(t, int32(1), run.txCounter.commits.Load())
		})
	}
}

func TestCaptureResultWorker_Process_InsertFailure(t *testing.T) {
	t.Parallel()

	errOutboxDown := errors.New("outbox insert failed")

	tests := []struct {
		name  string
		jobID bool
	}{
		{name: "insert failure for a commit rolls back and returns the error"},
		{name: "insert failure for a showcase job rolls back and returns the error", jobID: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			run.writer.insertFn = func(context.Context, ...outbox.Event) error { return errOutboxDown }
			if tt.jobID {
				run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }
			}

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, successResult(uuid.New())))

			require.ErrorIs(t, err, errOutboxDown)
			assert.Equal(t, int32(1), run.txCounter.rollbacks.Load(), "rollbacks")
			assert.Equal(t, int32(0), run.txCounter.commits.Load(), "commits")
			assert.Empty(t, run.writer.events)
		})
	}
}

func TestCaptureResultWorker_Process_StoreError(t *testing.T) {
	t.Parallel()

	errDBDown := errors.New("db down")
	errBegin := errors.New("begin failed")

	tests := []struct {
		name          string
		setup         func(run *captureRun)
		wantErr       error
		wantRollbacks int32
	}{
		{
			name: "commit write error rolls back and returns the error",
			setup: func(run *captureRun) {
				run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return errDBDown }
			},
			wantErr:       errDBDown,
			wantRollbacks: 1,
		},
		{
			name: "showcase write error rolls back and returns the error",
			setup: func(run *captureRun) {
				run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }
				run.store.updateShowcaseCaptureFn = func(context.Context, uuid.UUID, json.RawMessage) error { return errDBDown }
			},
			wantErr:       errDBDown,
			wantRollbacks: 1,
		},
		{
			name: "owner lookup error rolls back and returns the error",
			setup: func(run *captureRun) {
				run.store.getCommitFn = func(context.Context, uuid.UUID) (store.GitHubCommitForDraft, error) {
					return store.GitHubCommitForDraft{}, errDBDown
				}
			},
			wantErr:       errDBDown,
			wantRollbacks: 1,
		},
		{
			name: "BeginTx error is returned and nothing is written",
			setup: func(run *captureRun) {
				run.store.beginTx = func(context.Context) (context.Context, *platformdb.Tx, error) { return nil, nil, errBegin }
			},
			wantErr: errBegin,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			tt.setup(run)

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, successResult(uuid.New())))

			require.ErrorIs(t, err, tt.wantErr)
			assert.False(t, errors.Is(err, consume.ErrAlreadyDone))
			assert.Empty(t, run.writer.events)
			assert.Equal(t, int32(0), run.txCounter.commits.Load(), "commits")
			assert.Equal(t, tt.wantRollbacks, run.txCounter.rollbacks.Load(), "rollbacks")
		})
	}
}

func TestCaptureResultWorker_Process_NoMatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		msg  func(id uuid.UUID) CaptureResultMessage
	}{
		{name: "success result with no commit and no job returns nil and sends no event", msg: successResult},
		{name: "failure result with no commit and no job returns nil and sends no event", msg: func(id uuid.UUID) CaptureResultMessage { return failureResult(id, "boom") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }
			run.store.updateShowcaseCaptureFn = func(context.Context, uuid.UUID, json.RawMessage) error {
				return fmt.Errorf("update job: %w", store.ErrNotFound)
			}

			err := run.worker.Process(tracedContext(t), captureEnvelope(t, tt.msg(uuid.New())))

			require.NoError(t, err)
			assert.Empty(t, run.writer.events)
			assert.Empty(t, run.store.showcaseFailWrites)
			assert.Equal(t, int32(0), run.txCounter.commits.Load(), "nothing is committed")
		})
	}
}

func TestCaptureResultWorker_Process_Malformed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data map[string]any
	}{
		{name: "empty data returns ErrMalformed", data: nil},
		{name: "wrong data type returns ErrMalformed", data: map[string]any{"commit_id": 12, "success": "yes"}},
		{name: "nil commit_id returns ErrMalformed", data: map[string]any{"commit_id": uuid.Nil.String(), "sha": "abc", "success": true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			envelope := kafka.EventMessage{ID: uuid.NewString(), Type: "github.capture.result", Data: tt.data}

			err := run.worker.Process(tracedContext(t), envelope)

			require.ErrorIs(t, err, consume.ErrMalformed)
			assert.Equal(t, 0, run.store.beginCalls, "no store call")
			assert.Empty(t, run.store.commitWrites)
			assert.Empty(t, run.store.showcaseWrites)
			assert.Empty(t, run.writer.events)
		})
	}
}

func TestCaptureResultWorker_OnExhausted(t *testing.T) {
	t.Parallel()

	commitID := uuid.New()

	tests := []struct {
		name string
	}{
		{name: "a commit is marked failed with the reason text in the error field"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			envelope := captureEnvelope(t, successResult(commitID))

			run.worker.OnExhausted(context.Background(), envelope, errors.New("retries used up"))

			require.Len(t, run.store.commitWrites, 1)
			assert.Equal(t, commitID, run.store.commitWrites[0].id)
			saved := map[string]string{}
			require.NoError(t, json.Unmarshal(run.store.commitWrites[0].payload, &saved))
			assert.Equal(t, wantCaptureNotSavedReason, saved["error"])
			assert.NotContains(t, string(run.store.commitWrites[0].payload), "retries used up", "no internal error text")
			assert.Empty(t, run.store.showcaseFailWrites)
			assert.Empty(t, run.writer.events)
		})
	}
}

func TestCaptureResultWorker_OnExhausted_Showcase(t *testing.T) {
	t.Parallel()

	jobID := uuid.New()

	tests := []struct {
		name string
	}{
		{name: "a commit miss marks the showcase job failed with the reason text"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := newCaptureRun()
			run.store.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }

			run.worker.OnExhausted(context.Background(), captureEnvelope(t, successResult(jobID)), errors.New("retries used up"))

			require.Len(t, run.store.showcaseFailWrites, 1)
			assert.Equal(t, jobID, run.store.showcaseFailWrites[0].id)
			assert.Equal(t, wantCaptureNotSavedReason, run.store.showcaseFailWrites[0].errMsg)
		})
	}
}

func TestCaptureResultWorker_OnExhausted_WriteFails(t *testing.T) {
	t.Parallel()

	commitID := uuid.New()
	errDBDown := errors.New("db down")

	tests := []struct {
		name  string
		setup func(s *mockCaptureStore)
	}{
		{
			name: "commit write failure logs one error with the commit ID and does not panic",
			setup: func(s *mockCaptureStore) {
				s.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return errDBDown }
			},
		},
		{
			name: "showcase write failure logs one error with the job ID and does not panic",
			setup: func(s *mockCaptureStore) {
				s.updateFn = func(context.Context, uuid.UUID, json.RawMessage) error { return store.ErrNotFound }
				s.updateShowcaseFailedFn = func(context.Context, uuid.UUID, string) error { return errDBDown }
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			logger := observability.NewLoggerTo(&logs, zapcore.DebugLevel)
			captureStore := &mockCaptureStore{}
			tt.setup(captureStore)
			worker := NewCaptureResultWorker(captureStore, &mockOutboxWriter{}, logger)
			envelope := captureEnvelope(t, successResult(commitID))

			require.NotPanics(t, func() {
				worker.OnExhausted(context.Background(), envelope, errors.New("retries used up"))
			})

			errorLines := 0
			for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
				var entry map[string]any
				if err := json.Unmarshal(line, &entry); err != nil {
					continue
				}
				if entry["level"] == "error" {
					errorLines++
				}
			}
			assert.Equal(t, 1, errorLines, "one error log line")
			assert.Contains(t, logs.String(), commitID.String(), "the log names the commit or job ID")
		})
	}
}
