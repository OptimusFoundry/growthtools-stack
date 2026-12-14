package processor

import (
	"context"
	"errors"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/ai/componentmatcher"
	githubProcessor "meerkat/services/core/internal/github/processor"
	"meerkat/services/core/internal/infra/clients/aiclient"
	storybookclient "meerkat/services/core/internal/infra/clients/storybook"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// stubAIClient is a local componentmatcher.AIClient implementation used to
// drive componentmatcher.Matcher deterministically from within a
// ShowcaseProcessor test, without reaching across package boundaries into
// componentmatcher's own (test-only, unexported) mocks_test.go.
type stubAIClient struct {
	response string
	err      error
}

func (s *stubAIClient) CreateMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error) {
	return s.response, s.err
}

// storybookIndexWithButton returns a Storybook index containing a single
// "Button" story, matching what distinctComponentNames/storyIDsForComponent
// expect to derive from it.
func storybookIndexWithButton() storybookclient.Index {
	return storybookclient.Index{
		Entries: map[string]storybookclient.IndexEntry{
			"components-button--default": {
				ID:         "components-button--default",
				ImportPath: "./src/Button.stories.tsx",
				Type:       "story",
			},
		},
	}
}

func TestShowcaseProcessor_CreateShowcaseJob(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()
	brief := "a showcase brief about a form component"
	accountID := uuid.New()
	ownerUserID := uuid.New()
	connectionID := uuid.New()
	repoID := uuid.New()
	jobID := uuid.New()
	storybookURL := "https://storybook.example.com"

	createJobParams := store.CreateShowcaseJobParams{
		AccountID:     accountID,
		Brief:         brief,
		ComponentName: "Button",
		StoryIDs:      []string{"components-button--default"},
	}
	expectShowcaseLookups := func(ms *MockShowcaseStore, msc *MockStorybookClient) {
		ms.EXPECT().GetAccountByID(gomock.Any(), accountID).
			Return(store.Account{ID: accountID, OwnerUserID: ownerUserID}, nil)
		ms.EXPECT().GetGitHubConnectionByUserID(gomock.Any(), ownerUserID).
			Return(store.GitHubConnection{ID: connectionID}, nil)
		ms.EXPECT().ListGitHubReposByConnection(gomock.Any(), connectionID).
			Return([]store.GitHubRepo{{ID: repoID, StorybookURL: &storybookURL}}, nil)
		msc.EXPECT().FetchIndex(gomock.Any(), storybookURL).
			Return(storybookIndexWithButton(), nil)
	}
	errInsertBoom := errors.New("outbox insert boom")
	errStatusBoom := errors.New("status boom")
	errJobBoom := errors.New("job insert boom")
	errBeginBoom := errors.New("begin boom")
	errCommitBoom := errors.New("commit boom")

	tests := []struct {
		name       string
		aiClient   componentmatcher.AIClient
		setupMocks func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe)
		commitErr  error
		wantJobID  uuid.UUID
		wantErr    error
		// wantAlsoErr is a second error that the result must wrap.
		wantAlsoErr error
		// wantNotErr is an error that the result must not match.
		wantNotErr    error
		wantCommits   int32
		wantRollbacks int32
		// anyRollbacks skips the Rollback count (a deferred Rollback after a failed Commit is allowed).
		anyRollbacks bool
		checkErr     func(t *testing.T, err error)
	}{
		{
			name:     "commits job and status and event in one transaction",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				gomock.InOrder(
					ms.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin),
					ms.EXPECT().CreateShowcaseJob(gomock.Any(), createJobParams).
						DoAndReturn(func(ctx context.Context, _ store.CreateShowcaseJobParams) (store.ShowcaseJob, error) {
							assert.True(t, inTx(ctx), "job insert must run in the transaction")
							return store.ShowcaseJob{ID: jobID}, nil
						}),
					ms.EXPECT().UpdateShowcaseJobStatus(gomock.Any(), jobID, "capturing").
						DoAndReturn(func(ctx context.Context, _ uuid.UUID, _ string) error {
							assert.True(t, inTx(ctx), "status change must run in the transaction")
							return nil
						}),
					mp.EXPECT().Insert(gomock.Any(), gomock.Any()).
						DoAndReturn(func(ctx context.Context, events ...outbox.Event) error {
							assert.True(t, inTx(ctx), "outbox insert must run in the transaction")
							require.Len(t, events, 1)
							ev := events[0]
							assert.Equal(t, accountID, ev.AccountID)
							assert.Equal(t, topics.GitHubCaptureRequests, ev.Topic)
							assert.Equal(t, "showcase.capture.requested", ev.Type)
							assert.Equal(t, jobID.String(), ev.Key)
							req, ok := ev.Payload.(githubProcessor.CaptureRequest)
							require.True(t, ok, "payload must be a CaptureRequest")
							assert.Equal(t, jobID, req.CommitID)
							assert.Equal(t, jobID.String(), req.SHA)
							assert.Equal(t, []string{"components-button--default"}, req.StoryIDs)
							assert.Equal(t, storybookURL, req.StorybookURL)
							assert.NotEmpty(t, req.StoryComponents)
							return nil
						}),
				)
			},
			wantJobID:     jobID,
			wantCommits:   1,
			wantRollbacks: 0,
		},
		{
			name:     "insert fails rolls back and returns ErrPublishFailed",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				ms.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				ms.EXPECT().CreateShowcaseJob(gomock.Any(), createJobParams).Return(store.ShowcaseJob{ID: jobID}, nil)
				ms.EXPECT().UpdateShowcaseJobStatus(gomock.Any(), jobID, "capturing").Return(nil)
				mp.EXPECT().Insert(gomock.Any(), gomock.Any()).Return(errInsertBoom)
			},
			wantErr:       ErrPublishFailed,
			wantAlsoErr:   errInsertBoom,
			wantCommits:   0,
			wantRollbacks: 1,
		},
		{
			name:     "oversized event returns ErrCaptureRequestTooLarge",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				ms.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				ms.EXPECT().CreateShowcaseJob(gomock.Any(), createJobParams).Return(store.ShowcaseJob{ID: jobID}, nil)
				ms.EXPECT().UpdateShowcaseJobStatus(gomock.Any(), jobID, "capturing").Return(nil)
				mp.EXPECT().Insert(gomock.Any(), gomock.Any()).
					Return(&outbox.EventTooLargeError{Topic: topics.GitHubCaptureRequests, Type: "showcase.capture.requested", Size: 2 << 20, Limit: 1 << 20})
			},
			wantErr:       ErrCaptureRequestTooLarge,
			wantNotErr:    ErrPublishFailed,
			wantCommits:   0,
			wantRollbacks: 1,
		},
		{
			name:     "status change fails",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				ms.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				ms.EXPECT().CreateShowcaseJob(gomock.Any(), createJobParams).Return(store.ShowcaseJob{ID: jobID}, nil)
				ms.EXPECT().UpdateShowcaseJobStatus(gomock.Any(), jobID, "capturing").Return(errStatusBoom)
				// No Insert expectation: gomock fails the test if the event is written.
			},
			wantErr:       errStatusBoom,
			wantNotErr:    ErrPublishFailed,
			wantCommits:   0,
			wantRollbacks: 1,
		},
		{
			name:     "job insert fails",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				ms.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				ms.EXPECT().CreateShowcaseJob(gomock.Any(), createJobParams).Return(store.ShowcaseJob{}, errJobBoom)
			},
			wantErr:       errJobBoom,
			wantNotErr:    ErrPublishFailed,
			wantCommits:   0,
			wantRollbacks: 1,
		},
		{
			name:     "begin fails",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				ms.EXPECT().BeginTx(gomock.Any()).Return(nil, nil, errBeginBoom)
			},
			wantErr:    errBeginBoom,
			wantNotErr: ErrPublishFailed,
		},
		{
			name:     "commit fails",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				expectShowcaseLookups(ms, msc)
				ms.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				ms.EXPECT().CreateShowcaseJob(gomock.Any(), createJobParams).Return(store.ShowcaseJob{ID: jobID}, nil)
				ms.EXPECT().UpdateShowcaseJobStatus(gomock.Any(), jobID, "capturing").Return(nil)
				mp.EXPECT().Insert(gomock.Any(), gomock.Any()).Return(nil)
			},
			commitErr:    errCommitBoom,
			wantErr:      errCommitBoom,
			wantNotErr:   ErrPublishFailed,
			wantCommits:  1,
			anyRollbacks: true,
		},
		{
			name:     "returns ErrStorybookNotConfigured when account has no repo with storybook configured",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				ms.EXPECT().GetAccountByID(gomock.Any(), accountID).
					Return(store.Account{ID: accountID, OwnerUserID: ownerUserID}, nil)
				ms.EXPECT().GetGitHubConnectionByUserID(gomock.Any(), ownerUserID).
					Return(store.GitHubConnection{ID: connectionID}, nil)
				ms.EXPECT().ListGitHubReposByConnection(gomock.Any(), connectionID).
					Return([]store.GitHubRepo{{ID: repoID, StorybookURL: nil}}, nil)
			},
			wantErr: ErrStorybookNotConfigured,
		},
		{
			name:     "returns ErrNoComponentMatch when AI resolver returns no confident match",
			aiClient: &stubAIClient{response: "NONE"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				ms.EXPECT().GetAccountByID(gomock.Any(), accountID).
					Return(store.Account{ID: accountID, OwnerUserID: ownerUserID}, nil)
				ms.EXPECT().GetGitHubConnectionByUserID(gomock.Any(), ownerUserID).
					Return(store.GitHubConnection{ID: connectionID}, nil)
				ms.EXPECT().ListGitHubReposByConnection(gomock.Any(), connectionID).
					Return([]store.GitHubRepo{{ID: repoID, StorybookURL: &storybookURL}}, nil)
				msc.EXPECT().FetchIndex(gomock.Any(), storybookURL).
					Return(storybookIndexWithButton(), nil)
				// No CreateShowcaseJob / Publish expectations: gomock will fail
				// the test if either is unexpectedly called.
			},
			wantErr: ErrNoComponentMatch,
		},
		{
			name:     "propagates AI transport error unwrapped, not ErrNoComponentMatch",
			aiClient: &stubAIClient{err: errors.New("ai transport error")},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				ms.EXPECT().GetAccountByID(gomock.Any(), accountID).
					Return(store.Account{ID: accountID, OwnerUserID: ownerUserID}, nil)
				ms.EXPECT().GetGitHubConnectionByUserID(gomock.Any(), ownerUserID).
					Return(store.GitHubConnection{ID: connectionID}, nil)
				ms.EXPECT().ListGitHubReposByConnection(gomock.Any(), connectionID).
					Return([]store.GitHubRepo{{ID: repoID, StorybookURL: &storybookURL}}, nil)
				msc.EXPECT().FetchIndex(gomock.Any(), storybookURL).
					Return(storybookIndexWithButton(), nil)
			},
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrNoComponentMatch)
				assert.Contains(t, err.Error(), "ai transport error")
			},
		},
		{
			name:     "propagates an unexpected store error from GetAccountByID",
			aiClient: &stubAIClient{response: "Button"},
			setupMocks: func(ms *MockShowcaseStore, msc *MockStorybookClient, mp *MockOutboxWriter, tx *txProbe) {
				ms.EXPECT().GetAccountByID(gomock.Any(), accountID).
					Return(store.Account{}, errors.New("db unavailable"))
			},
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrStorybookNotConfigured)
				assert.NotErrorIs(t, err, ErrNoComponentMatch)
				assert.NotErrorIs(t, err, ErrPublishFailed)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			ms := NewMockShowcaseStore(ctrl)
			msc := NewMockStorybookClient(ctrl)
			mp := NewMockOutboxWriter(ctrl)
			tx := newTxProbe(tt.commitErr)
			tt.setupMocks(ms, msc, mp, tx)

			matcher := componentmatcher.New(tt.aiClient, logger)
			proc := New(ms, msc, matcher, mp, logger)

			gotJobID, err := proc.CreateShowcaseJob(context.Background(), accountID, brief)

			assert.Equal(t, tt.wantCommits, tx.commits.Load(), "Commit calls")
			if !tt.anyRollbacks {
				assert.Equal(t, tt.wantRollbacks, tx.rollbacks.Load(), "Rollback calls")
			}
			if tt.checkErr != nil {
				tt.checkErr(t, err)
				return
			}
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				if tt.wantAlsoErr != nil {
					assert.ErrorIs(t, err, tt.wantAlsoErr)
				}
				if tt.wantNotErr != nil {
					assert.NotErrorIs(t, err, tt.wantNotErr)
				}
				assert.Equal(t, uuid.Nil, gotJobID)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantJobID, gotJobID)
		})
	}
}
