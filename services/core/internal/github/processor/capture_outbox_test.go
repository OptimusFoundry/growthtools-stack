package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const (
	captureReadmeWithAppURL = "App: https://myapp.example.com"
	captureFrontendDiff     = "diff --git a/webapp/src/App.tsx b/webapp/src/App.tsx\n+added line"

	reasonInsertFailed = "capture request could not be queued; start the capture again"
)

// expectCaptureInsert expects one Insert call with one capture event for the test repo, and passes
// the decoded request to check.
func expectCaptureInsert(t *testing.T, writer *MockOutboxWriter, check func(req CaptureRequest)) *gomock.Call {
	t.Helper()
	return writer.EXPECT().Insert(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, events ...outbox.Event) error {
			require.Len(t, events, 1)
			event := events[0]
			assert.Equal(t, testCaptureAccountID, event.AccountID)
			assert.Equal(t, topics.GitHubCaptureRequests, event.Topic)
			assert.Equal(t, "github.capture.requested", event.Type)
			req, ok := event.Payload.(CaptureRequest)
			require.True(t, ok, "payload must be a CaptureRequest, got %T", event.Payload)
			assert.Equal(t, req.CommitID.String(), event.Key)
			if check != nil {
				check(req)
			}
			return nil
		})
}

// expectCaptureFailed expects one UpdateGitHubCommitCapture call that writes the failure reason.
func expectCaptureFailed(t *testing.T, githubStore *MockGitHubStore, commitID uuid.UUID, wantReason string, writeErr error) *gomock.Call {
	t.Helper()
	return githubStore.EXPECT().UpdateGitHubCommitCapture(gomock.Any(), commitID, gomock.Any()).
		DoAndReturn(func(_ context.Context, _ uuid.UUID, captureOutput json.RawMessage) error {
			var written struct {
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(captureOutput, &written))
			assert.Equal(t, wantReason, written.Error)
			return writeErr
		})
}

func TestGitHubProcessor_EnqueueCaptureRequests_InsertFails(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name string
	}{
		{name: "generic insert error marks each commit failed and the second commit still runs"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			githubStore := NewMockGitHubStore(ctrl)
			githubClient := NewMockGitHubClient(ctrl)
			outboxWriter := NewMockOutboxWriter(ctrl)

			connID := uuid.New()
			repo := makeRepo(connID)
			firstCommit := makeCommit("insert-fail-1", "feat: first")
			secondCommit := makeCommit("insert-fail-2", "feat: second")

			githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
				Return(store.GitHubConnection{ID: connID, AccessToken: "tok"}, nil)
			githubClient.EXPECT().GetRepoReadme(gomock.Any(), "tok", "alice", "myrepo").Return(captureReadmeWithAppURL, nil)
			githubClient.EXPECT().GetCommitDiff(gomock.Any(), "tok", "alice", "myrepo", gomock.Any()).
				Return(captureFrontendDiff, nil).Times(2)
			outboxWriter.EXPECT().Insert(gomock.Any(), gomock.Any()).Return(errors.New("db exploded")).Times(2)
			expectCaptureFailed(t, githubStore, firstCommit.ID, reasonInsertFailed, nil)
			expectCaptureFailed(t, githubStore, secondCommit.ID, reasonInsertFailed, nil)

			proc := NewWithOAuth(githubStore, githubClient, outboxWriter, testWebhookSecret, "client-id", "http://localhost", logger)
			proc.enqueueCaptureRequests(context.Background(), repo, []store.GitHubCommit{firstCommit, secondCommit}, false)
		})
	}
}

func TestGitHubProcessor_EnqueueCaptureRequests_TooLarge(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name      string
		insertErr error
	}{
		{
			name:      "too large error marks the commit failed with the size and the limit",
			insertErr: &outbox.EventTooLargeError{Topic: topics.GitHubCaptureRequests, Type: "github.capture.requested", Size: 1_200_000, Limit: 1_000_000},
		},
		{
			name: "wrapped too large error is found with errors.As",
			insertErr: fmt.Errorf("write outbox: %w",
				&outbox.EventTooLargeError{Topic: topics.GitHubCaptureRequests, Type: "github.capture.requested", Size: 1_200_000, Limit: 1_000_000}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			githubStore := NewMockGitHubStore(ctrl)
			githubClient := NewMockGitHubClient(ctrl)
			outboxWriter := NewMockOutboxWriter(ctrl)

			connID := uuid.New()
			repo := makeRepo(connID)
			commit := makeCommit("too-large-1", "feat: huge")

			githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
				Return(store.GitHubConnection{ID: connID, AccessToken: "tok"}, nil)
			githubClient.EXPECT().GetRepoReadme(gomock.Any(), "tok", "alice", "myrepo").Return(captureReadmeWithAppURL, nil)
			githubClient.EXPECT().GetCommitDiff(gomock.Any(), "tok", "alice", "myrepo", "too-large-1").Return(captureFrontendDiff, nil)
			outboxWriter.EXPECT().Insert(gomock.Any(), gomock.Any()).Return(tt.insertErr)
			expectCaptureFailed(t, githubStore, commit.ID,
				"capture request is too large to queue (1200000 bytes, limit 1000000 bytes)", nil)

			proc := NewWithOAuth(githubStore, githubClient, outboxWriter, testWebhookSecret, "client-id", "http://localhost", logger)
			proc.enqueueCaptureRequests(context.Background(), repo, []store.GitHubCommit{commit}, false)
		})
	}
}

func TestGitHubProcessor_EnqueueCaptureRequests_EarlyFailures(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name       string
		mocks      func(githubStore *MockGitHubStore, githubClient *MockGitHubClient, connID uuid.UUID)
		wantReason string
	}{
		{
			name: "connection lookup fails",
			mocks: func(githubStore *MockGitHubStore, _ *MockGitHubClient, connID uuid.UUID) {
				githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
					Return(store.GitHubConnection{}, errors.New("db exploded"))
			},
			wantReason: "could not load the GitHub connection for this repo; start the capture again",
		},
		{
			name: "README fetch fails",
			mocks: func(githubStore *MockGitHubStore, githubClient *MockGitHubClient, connID uuid.UUID) {
				githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
					Return(store.GitHubConnection{ID: connID, AccessToken: "tok"}, nil)
				githubClient.EXPECT().GetRepoReadme(gomock.Any(), "tok", "alice", "myrepo").
					Return("", errors.New("github 500: internal detail"))
			},
			wantReason: "could not read the README of this repo from GitHub; start the capture again",
		},
		{
			name: "README has no app URL",
			mocks: func(githubStore *MockGitHubStore, githubClient *MockGitHubClient, connID uuid.UUID) {
				githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
					Return(store.GitHubConnection{ID: connID, AccessToken: "tok"}, nil)
				githubClient.EXPECT().GetRepoReadme(gomock.Any(), "tok", "alice", "myrepo").
					Return("# Project\n\nSee docs at https://docs.example.com", nil)
			},
			wantReason: "the README of this repo has no line with an App URL; add one and start the capture again",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			githubStore := NewMockGitHubStore(ctrl)
			githubClient := NewMockGitHubClient(ctrl)
			outboxWriter := NewMockOutboxWriter(ctrl) // no Insert expectation: any call fails the test

			connID := uuid.New()
			repo := makeRepo(connID)
			commit := makeCommit("early-fail-1", "feat: thing")

			tt.mocks(githubStore, githubClient, connID)
			expectCaptureFailed(t, githubStore, commit.ID, tt.wantReason, nil)

			proc := NewWithOAuth(githubStore, githubClient, outboxWriter, testWebhookSecret, "client-id", "http://localhost", logger)
			proc.enqueueCaptureRequests(context.Background(), repo, []store.GitHubCommit{commit}, false)
		})
	}
}

func TestGitHubProcessor_EnqueueCaptureRequests_FailureWriteFails(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name string
	}{
		{name: "insert fails and the failure write fails too, so core logs and returns"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			githubStore := NewMockGitHubStore(ctrl)
			githubClient := NewMockGitHubClient(ctrl)
			outboxWriter := NewMockOutboxWriter(ctrl)

			connID := uuid.New()
			repo := makeRepo(connID)
			commit := makeCommit("write-fail-1", "feat: thing")

			githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
				Return(store.GitHubConnection{ID: connID, AccessToken: "tok"}, nil)
			githubClient.EXPECT().GetRepoReadme(gomock.Any(), "tok", "alice", "myrepo").Return(captureReadmeWithAppURL, nil)
			githubClient.EXPECT().GetCommitDiff(gomock.Any(), "tok", "alice", "myrepo", "write-fail-1").Return(captureFrontendDiff, nil)
			outboxWriter.EXPECT().Insert(gomock.Any(), gomock.Any()).Return(errors.New("db exploded"))
			expectCaptureFailed(t, githubStore, commit.ID, reasonInsertFailed, errors.New("write exploded")).Times(1)

			proc := NewWithOAuth(githubStore, githubClient, outboxWriter, testWebhookSecret, "client-id", "http://localhost", logger)
			require.NotPanics(t, func() {
				proc.enqueueCaptureRequests(context.Background(), repo, []store.GitHubCommit{commit}, false)
			})
		})
	}
}

func TestGitHubProcessor_CaptureRequest_KeepsTraceID(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()
	const traceID = "0123456789abcdef0123456789abcdef"

	tests := []struct {
		name string
		call func(t *testing.T, ctx context.Context, proc *GitHubProcessor, githubStore *MockGitHubStore, repo store.GitHubRepo, commit store.GitHubCommit)
	}{
		{
			name: "RetryCapture passes the trace ID on after the client context is cancelled",
			call: func(t *testing.T, ctx context.Context, proc *GitHubProcessor, githubStore *MockGitHubStore, repo store.GitHubRepo, commit store.GitHubCommit) {
				userID := uuid.New()
				commit.RepoID = repo.ID
				githubStore.EXPECT().GetGitHubCommitByIDForUser(gomock.Any(), userID, commit.ID).Return(commit, nil)
				githubStore.EXPECT().GetGitHubRepoByID(gomock.Any(), repo.ID).Return(repo, nil)
				githubStore.EXPECT().ResetGitHubCommitCapture(gomock.Any(), commit.ID).Return(nil)
				githubStore.EXPECT().MarkGitHubCommitCaptureRequested(gomock.Any(), commit.ID).Return(true, nil)
				require.NoError(t, proc.RetryCapture(ctx, userID, commit.ID))
			},
		},
		{
			name: "HandleWebhookEvent passes the trace ID on after the client context is cancelled",
			call: func(t *testing.T, ctx context.Context, proc *GitHubProcessor, githubStore *MockGitHubStore, repo store.GitHubRepo, commit store.GitHubCommit) {
				repo.GitHubRepoID = 999
				repo.WebhookSecret = "per-repo-secret"
				payload, err := json.Marshal(map[string]any{
					"action": "completed",
					"workflow_run": map[string]any{
						"head_sha":   commit.SHA,
						"conclusion": "success",
					},
					"repository": map[string]any{
						"id":    int64(999),
						"name":  repo.Name,
						"owner": map[string]string{"login": repo.Owner},
					},
				})
				require.NoError(t, err)
				githubStore.EXPECT().GetGitHubEventByDeliveryID(gomock.Any(), "delivery-trace").Return(store.GitHubEvent{}, store.ErrNotFound)
				githubStore.EXPECT().GetGitHubRepoByGitHubID(gomock.Any(), int64(999)).Return(repo, nil)
				githubStore.EXPECT().CreateGitHubEvent(gomock.Any(), gomock.Any()).Return(store.GitHubEvent{ID: uuid.New()}, nil)
				githubStore.EXPECT().GetGitHubCommitByRepoSHA(gomock.Any(), repo.ID, commit.SHA).Return(commit, nil)
				githubStore.EXPECT().MarkGitHubCommitCaptureRequested(gomock.Any(), commit.ID).Return(true, nil)
				require.NoError(t, proc.HandleWebhookEvent(ctx, "delivery-trace", "workflow_run", payload, validSignatureWith(payload, "per-repo-secret")))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			githubStore := NewMockGitHubStore(ctrl)
			githubClient := NewMockGitHubClient(ctrl)
			outboxWriter := NewMockOutboxWriter(ctrl)

			connID := uuid.New()
			repo := makeRepo(connID)
			commit := makeCommit("trace-sha", "feat: thing")

			githubStore.EXPECT().GetGitHubConnectionByID(gomock.Any(), connID).
				Return(store.GitHubConnection{ID: connID, AccessToken: "tok"}, nil)
			githubClient.EXPECT().GetRepoReadme(gomock.Any(), "tok", "alice", "myrepo").Return(captureReadmeWithAppURL, nil)
			githubClient.EXPECT().GetCommitDiff(gomock.Any(), "tok", "alice", "myrepo", "trace-sha").Return(captureFrontendDiff, nil)
			outboxWriter.EXPECT().Insert(gomock.Any(), gomock.Any()).
				DoAndReturn(func(insertCtx context.Context, _ ...outbox.Event) error {
					assert.NoError(t, insertCtx.Err(), "the insert context must outlive the cancelled client context")
					assert.Equal(t, traceID, observability.TraceIDFromContext(insertCtx))
					return nil
				})

			ctx, err := observability.ContextWithTraceID(context.Background(), traceID)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(ctx)
			cancel()

			proc := NewWithOAuth(githubStore, githubClient, outboxWriter, testWebhookSecret, "client-id", "http://localhost", logger)
			tt.call(t, ctx, &proc, githubStore, repo, commit)
		})
	}
}
