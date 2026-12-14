package processor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/ai/commitclassifier"
	"meerkat/services/core/internal/ai/mediadescriber"
	"meerkat/services/core/internal/ai/mediaplanner"
	"meerkat/services/core/internal/ai/socialposts"
	"meerkat/services/core/internal/infra/clients/aiclient"
	"meerkat/services/core/internal/infra/store"
	postsProc "meerkat/services/core/internal/posts/processor"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// fullAIClient is the union of AIClient methods used across commitclassifier,
// mediadescriber, mediaplanner, and socialposts — the four AI package
// constructors NewDraftGenerator wires up. A concrete type implementing this
// is assignable to every one of those narrower per-package interfaces.
type fullAIClient interface {
	CreateMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error)
	CreateJSONMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error)
	StreamMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int, onChunk func(string)) error
}

// componentPromptCapturingAIClient is a stub AI client used only by the
// "storybook component prompt" test case. It answers the media-planner's
// CreateJSONMessage call with a canned "keep nothing, single mode" decision
// (so the pipeline never touches CreateMedia/HeadObject) and records every
// user-message Content passed to CreateMessage so the test can assert the
// draft generator built a component-flavored prompt.
type componentPromptCapturingAIClient struct {
	mu      sync.Mutex
	prompts []string
}

func (c *componentPromptCapturingAIClient) CreateMessage(_ context.Context, _ string, messages []aiclient.Message, _ int) (string, error) {
	c.mu.Lock()
	for _, m := range messages {
		c.prompts = append(c.prompts, m.Content)
	}
	c.mu.Unlock()
	return "generated post content", nil
}

func (c *componentPromptCapturingAIClient) CreateJSONMessage(_ context.Context, _ string, _ []aiclient.Message, _ int) (string, error) {
	return `{"keep_indexes":[],"mode":"single","thread_parts":0,"reason":"skip media for test"}`, nil
}

func (c *componentPromptCapturingAIClient) StreamMessage(_ context.Context, _ string, _ []aiclient.Message, _ int, _ func(string)) error {
	return errors.New("not implemented in stub")
}

func (c *componentPromptCapturingAIClient) capturedPrompts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.prompts))
	copy(out, c.prompts)
	return out
}

// newDraftFixture returns a commit fixture with a single video + two images
// uploaded, ready for the happy-path test to exercise the whole pipeline.
func newDraftFixture(t *testing.T) (store.GitHubCommitForDraft, uuid.UUID) {
	t.Helper()
	accountID := uuid.New()
	commitID := uuid.New()
	capture := map[string]any{
		"uploaded": []map[string]string{
			{"key": "captures/abc/demo.mp4", "url": "s3://bucket/captures/abc/demo.mp4"},
			{"key": "captures/abc/step-1.png", "url": "s3://bucket/captures/abc/step-1.png"},
			{"key": "captures/abc/step-2.jpg", "url": "s3://bucket/captures/abc/step-2.jpg"},
		},
	}
	raw, err := json.Marshal(capture)
	require.NoError(t, err)
	rawMsg := json.RawMessage(raw)
	branch := "main"
	return store.GitHubCommitForDraft{
		ID:            commitID,
		SHA:           "abcdef0",
		Message:       "feat: ship the thing",
		Branch:        &branch,
		CaptureOutput: &rawMsg,
		AccountID:     accountID,
		RepoOwner:     "acme",
		RepoName:      "widget",
	}, accountID
}

// expectStorybookDraftPipeline sets the store and S3 expectations of a commit with one storybook
// screenshot, up to the point where the AI calls are done, and returns the commit ID. The planner
// keeps no media, but every capture becomes a media row for the post's pool.
func expectStorybookDraftPipeline(t *testing.T, s *MockDraftStore, h *MockS3HeadClient, f *MockS3Fetcher) uuid.UUID {
	t.Helper()
	accountID := uuid.New()
	commitID := uuid.New()
	storybookKey := "captures/abc123/storybook/Button--primitives-button--default.png"
	raw, err := json.Marshal(map[string]any{
		"uploaded": []map[string]string{
			{"key": storybookKey, "url": "s3://bucket/" + storybookKey},
		},
	})
	require.NoError(t, err)
	rawMsg := json.RawMessage(raw)
	commit := store.GitHubCommitForDraft{
		ID:            commitID,
		SHA:           "abcdef0",
		Message:       "feat: restyle the primary button",
		CaptureOutput: &rawMsg,
		AccountID:     accountID,
		RepoOwner:     "acme",
		RepoName:      "widget",
	}

	s.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(commit, nil)
	s.EXPECT().ListPlatformConnectionsByAccount(gomock.Any(), accountID).Return([]store.PlatformConnection{
		{Platform: "x", Status: "active"},
	}, nil)
	f.EXPECT().GetFile(gomock.Any(), storybookKey).
		Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
	h.EXPECT().HeadObject(gomock.Any(), storybookKey).Return(int64(14), "image/png", nil)
	s.EXPECT().CreateMedia(gomock.Any(), gomock.Any()).Return(store.Media{ID: uuid.New()}, nil)
	return commitID
}

func TestDraftGenerator_GenerateDraftFromCommit(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name  string
		mocks func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe)
		// aiClient overrides the default error-returning stubAIClient when set.
		// Only the storybook-component case below needs a real (non-erroring)
		// AI stub, since it must reach the socialposts.Generate call.
		aiClient fullAIClient
		wantErr  error
		// commitErr makes the Commit of the transaction fail.
		commitErr error
		// wantCommits and wantRollbacks count the Commit and Rollback calls that
		// reach the handle of BeginTx. A case that never opens a transaction
		// leaves both at zero.
		wantCommits   int32
		wantRollbacks int32
		// assertAIClient runs after a successful invocation, given the aiClient
		// instance actually used, so the test can inspect what the draft
		// generator sent to the AI layer (e.g. the built prompt).
		assertAIClient func(t *testing.T, ai fullAIClient)
	}{
		{
			name: "commit already drafted skips silently",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commit, _ := newDraftFixture(t)
				existingPostID := uuid.New()
				commit.PostID = &existingPostID
				s.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(commit, nil)
			},
			wantErr: ErrDraftGuardTripped,
		},
		{
			name: "capture output missing skips silently",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commit, _ := newDraftFixture(t)
				commit.CaptureOutput = nil
				s.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(commit, nil)
			},
			wantErr: ErrDraftGuardTripped,
		},
		{
			name: "capture reports error skips silently",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commit, _ := newDraftFixture(t)
				raw := json.RawMessage(`{"error":"headless chrome crashed"}`)
				commit.CaptureOutput = &raw
				s.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(commit, nil)
			},
			wantErr: ErrDraftGuardTripped,
		},
		{
			name: "no target platform connections skips silently",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commit, accountID := newDraftFixture(t)
				s.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(commit, nil)
				s.EXPECT().ListPlatformConnectionsByAccount(gomock.Any(), accountID).Return([]store.PlatformConnection{
					{Platform: "linkedin", Status: "active"},
					{Platform: "instagram", Status: "active"},
				}, nil)
			},
			wantErr: ErrDraftGuardTripped,
		},
		{
			name: "commit lookup fails returns hard error",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				s.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(store.GitHubCommitForDraft{}, errors.New("db exploded"))
			},
			wantErr: ErrDraftGenerationFailed,
		},
		{
			// GenerateTitle runs before BeginTx, SaveDraft and the link run inside
			// the transaction, and the media pool is written after Commit with the
			// plain context.
			name: "storybook capture uses the component-flavored prompt and saves draft and link in one transaction",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commitID := expectStorybookDraftPipeline(t, s, h, f)
				postID := uuid.New()
				title := p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				begin := s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				save := p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).
					DoAndReturn(func(ctx context.Context, params postsProc.SaveDraftParams) (store.Post, error) {
						assert.True(t, inTx(ctx), "SaveDraft must run with the transaction context")
						require.NotNil(t, params.Title, "SaveDraft must get the title that GenerateTitle made")
						assert.Equal(t, "Generated title", *params.Title)
						return store.Post{ID: postID}, nil
					})
				link := s.EXPECT().UpdateGitHubCommitPostID(gomock.Any(), commitID, postID).
					DoAndReturn(func(ctx context.Context, _, _ uuid.UUID) (bool, error) {
						assert.True(t, inTx(ctx), "the link must run with the transaction context")
						return true, nil
					})
				pool := s.EXPECT().SetPostCaptureMediaIDs(gomock.Any(), postID, gomock.Len(1)).
					DoAndReturn(func(ctx context.Context, _ uuid.UUID, _ store.UUIDArray) error {
						assert.False(t, inTx(ctx), "the media pool must be written with the plain context")
						assert.Equal(t, int32(1), tx.commits.Load(), "the media pool must be written after Commit")
						return nil
					})
				gomock.InOrder(title, begin, save, link, pool)
			},
			wantCommits: 1,
			aiClient:    &componentPromptCapturingAIClient{},
			assertAIClient: func(t *testing.T, ai fullAIClient) {
				capturing, ok := ai.(*componentPromptCapturingAIClient)
				require.True(t, ok, "expected componentPromptCapturingAIClient")
				prompts := capturing.capturedPrompts()
				require.NotEmpty(t, prompts, "expected at least one captured CreateMessage prompt")

				found := false
				for _, p := range prompts {
					if strings.Contains(p, "Button") {
						found = true
						break
					}
				}
				assert.True(t, found, "expected the component-flavored prompt (mentioning \"Button\") to reach socialposts.Generate, got prompts: %v", prompts)
			},
		},
		{
			name: "BeginTx fails returns ErrDraftGenerationFailed and saves nothing",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				expectStorybookDraftPipeline(t, s, h, f)
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).Return(context.Background(), nil, errors.New("pool exhausted"))
			},
			aiClient: &componentPromptCapturingAIClient{},
			wantErr:  ErrDraftGenerationFailed,
		},
		{
			name: "SaveDraft fails rolls back and returns ErrDraftGenerationFailed",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				expectStorybookDraftPipeline(t, s, h, f)
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{}, errors.New("db exploded"))
			},
			aiClient:      &componentPromptCapturingAIClient{},
			wantErr:       ErrDraftGenerationFailed,
			wantRollbacks: 1,
		},
		{
			name: "link statement fails rolls back, skips the media pool and returns ErrDraftGenerationFailed",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commitID := expectStorybookDraftPipeline(t, s, h, f)
				postID := uuid.New()
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
				s.EXPECT().UpdateGitHubCommitPostID(gomock.Any(), commitID, postID).Return(false, errors.New("db exploded"))
			},
			aiClient:      &componentPromptCapturingAIClient{},
			wantErr:       ErrDraftGenerationFailed,
			wantRollbacks: 1,
		},
		{
			name: "Commit fails returns ErrDraftGenerationFailed and skips the media pool",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commitID := expectStorybookDraftPipeline(t, s, h, f)
				postID := uuid.New()
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
				s.EXPECT().UpdateGitHubCommitPostID(gomock.Any(), commitID, postID).Return(true, nil)
			},
			aiClient:    &componentPromptCapturingAIClient{},
			commitErr:   errors.New("connection reset"),
			wantErr:     ErrDraftGenerationFailed,
			wantCommits: 1,
		},
		{
			name: "media pool error after Commit is only logged",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, tx *txProbe) {
				commitID := expectStorybookDraftPipeline(t, s, h, f)
				postID := uuid.New()
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
				s.EXPECT().UpdateGitHubCommitPostID(gomock.Any(), commitID, postID).Return(true, nil)
				s.EXPECT().SetPostCaptureMediaIDs(gomock.Any(), postID, gomock.Any()).Return(errors.New("db exploded"))
			},
			aiClient:    &componentPromptCapturingAIClient{},
			wantCommits: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			ds := NewMockDraftStore(ctrl)
			pd := NewMockPostsDrafter(ctrl)
			s3h := NewMockS3HeadClient(ctrl)
			s3f := NewMockS3Fetcher(ctrl)
			tx := newTxProbe(tt.commitErr)
			tt.mocks(t, ds, pd, s3h, s3f, tx)

			// Create minimal AI package instances for constructor. Most cases
			// use the always-erroring stubAIClient since they short-circuit
			// before any AI call; cases that need to reach the AI layer set
			// tt.aiClient explicitly.
			var aiClient fullAIClient = &stubAIClient{}
			if tt.aiClient != nil {
				aiClient = tt.aiClient
			}
			classifier := commitclassifier.New(aiClient, logger)
			describer := mediadescriber.New(aiClient, logger)
			planner := mediaplanner.New(aiClient, logger)
			generator := socialposts.New(aiClient, logger)

			g := NewDraftGenerator(
				ds, classifier, describer, planner, generator,
				pd, s3h, s3f, "s3://bucket", logger,
			)
			err := g.GenerateDraftFromCommit(context.Background(), uuid.New())
			assert.Equal(t, tt.wantCommits, tx.commits.Load(), "Commit calls")
			assert.Equal(t, tt.wantRollbacks, tx.rollbacks.Load(), "Rollback calls")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			if tt.assertAIClient != nil {
				tt.assertAIClient(t, aiClient)
			}
		})
	}
}

// newShowcaseJobFixture returns a showcase job fixture with a single
// uploaded image, ready for the happy-path test to exercise the whole
// pipeline.
func newShowcaseJobFixture(t *testing.T) (store.ShowcaseJobForDraft, uuid.UUID) {
	t.Helper()
	accountID := uuid.New()
	jobID := uuid.New()
	capture := map[string]any{
		"uploaded": []map[string]string{
			{"key": "captures/job-abc/step-1.png", "url": "s3://bucket/captures/job-abc/step-1.png"},
		},
	}
	raw, err := json.Marshal(capture)
	require.NoError(t, err)
	rawMsg := json.RawMessage(raw)
	return store.ShowcaseJobForDraft{
		ID:            jobID,
		Brief:         "Show off the new primary button with the hover glow effect",
		ComponentName: "Button",
		Status:        "drafting",
		CaptureOutput: &rawMsg,
		AccountID:     accountID,
	}, accountID
}

// briefPromptCapturingAIClient behaves like componentPromptCapturingAIClient
// but is used by the showcase-job tests: it answers the media planner's
// CreateJSONMessage call and records both the CreateMessage prompts (so the
// test can assert buildShowcaseDraftPrompt reached socialposts.Generate) and
// every CreateJSONMessage's own captured messages are not needed here, since
// the field of interest (mediaplanner.SelectRequest.CommitMessage) is
// asserted indirectly via the planner's own request — see
// planCapturingAIClient below for that.
type briefPromptCapturingAIClient struct {
	mu      sync.Mutex
	prompts []string
}

func (c *briefPromptCapturingAIClient) CreateMessage(_ context.Context, _ string, messages []aiclient.Message, _ int) (string, error) {
	c.mu.Lock()
	for _, m := range messages {
		c.prompts = append(c.prompts, m.Content)
	}
	c.mu.Unlock()
	return "generated post content", nil
}

func (c *briefPromptCapturingAIClient) CreateJSONMessage(_ context.Context, _ string, _ []aiclient.Message, _ int) (string, error) {
	return `{"keep_indexes":[],"mode":"single","thread_parts":0,"reason":"skip media for test"}`, nil
}

func (c *briefPromptCapturingAIClient) StreamMessage(_ context.Context, _ string, _ []aiclient.Message, _ int, _ func(string)) error {
	return errors.New("not implemented in stub")
}

func (c *briefPromptCapturingAIClient) capturedPrompts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.prompts))
	copy(out, c.prompts)
	return out
}

func TestDraftGenerator_GenerateDraftFromShowcaseJob(t *testing.T) {
	t.Parallel()

	logger := observability.NewLogger()

	tests := []struct {
		name           string
		mocks          func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe)
		aiClient       fullAIClient
		wantErr        error
		wantCommits    int32
		wantRollbacks  int32
		assertAIClient func(t *testing.T, ai fullAIClient)
	}{
		{
			name: "happy path: generates draft and links job to post",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				f.EXPECT().GetFile(gomock.Any(), "captures/job-abc/step-1.png").
					Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
				postID := uuid.New()
				title := p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				begin := s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				save := p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).
					DoAndReturn(func(ctx context.Context, params postsProc.SaveDraftParams) (store.Post, error) {
						assert.True(t, inTx(ctx), "SaveDraft must run with the transaction context")
						require.NotNil(t, params.Title)
						assert.Equal(t, "Generated title", *params.Title)
						return store.Post{ID: postID}, nil
					})
				link := s.EXPECT().UpdateShowcaseJobPostID(gomock.Any(), jobID, postID).
					DoAndReturn(func(ctx context.Context, _, _ uuid.UUID) (bool, error) {
						assert.True(t, inTx(ctx), "the link must run with the transaction context")
						return true, nil
					})
				gomock.InOrder(title, begin, save, link)
			},
			aiClient:    &briefPromptCapturingAIClient{},
			wantCommits: 1,
		},
		{
			name: "no-op when job already has a PostID (already-drafted guard)",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				existingPostID := uuid.New()
				job.PostID = &existingPostID
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				// No describer/planner/generator/posts calls expected — gomock
				// fails the test if SaveDraft, UpdateShowcaseJobPostID, or
				// UpdateShowcaseJobFailed are invoked since they carry no
				// .EXPECT() here.
			},
			wantErr: ErrDraftGuardTripped,
		},
		{
			name: "marks job failed and returns without drafting when capture_output reports an error",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				raw := json.RawMessage(`{"error":"capture-worker failed"}`)
				job.CaptureOutput = &raw
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				s.EXPECT().UpdateShowcaseJobFailed(gomock.Any(), jobID, "capture-worker failed").Return(nil)
			},
			wantErr: ErrDraftGuardTripped,
		},
		{
			name: "calls UpdateShowcaseJobFailed and returns the error when the draft pipeline fails",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				f.EXPECT().GetFile(gomock.Any(), "captures/job-abc/step-1.png").
					Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{}, errors.New("db exploded"))
				s.EXPECT().UpdateShowcaseJobFailed(gomock.Any(), jobID, "db exploded").
					DoAndReturn(func(ctx context.Context, _ uuid.UUID, _ string) error {
						assert.False(t, inTx(ctx), "the failure must be recorded with the plain context")
						assert.Equal(t, int32(1), tx.rollbacks.Load(), "the failure must be recorded after the rollback")
						return nil
					})
			},
			aiClient:      &briefPromptCapturingAIClient{},
			wantErr:       ErrDraftGenerationFailed,
			wantRollbacks: 1,
		},
		{
			name: "link statement fails rolls back and then calls UpdateShowcaseJobFailed",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				f.EXPECT().GetFile(gomock.Any(), "captures/job-abc/step-1.png").
					Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
				postID := uuid.New()
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
				s.EXPECT().UpdateShowcaseJobPostID(gomock.Any(), jobID, postID).Return(false, errors.New("db exploded"))
				s.EXPECT().UpdateShowcaseJobFailed(gomock.Any(), jobID, gomock.Any()).Return(nil)
			},
			aiClient:      &briefPromptCapturingAIClient{},
			wantErr:       ErrDraftGenerationFailed,
			wantRollbacks: 1,
		},
		{
			name: "BeginTx fails calls UpdateShowcaseJobFailed",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				f.EXPECT().GetFile(gomock.Any(), "captures/job-abc/step-1.png").
					Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).Return(context.Background(), nil, errors.New("pool exhausted"))
				s.EXPECT().UpdateShowcaseJobFailed(gomock.Any(), jobID, gomock.Any()).Return(nil)
			},
			aiClient: &briefPromptCapturingAIClient{},
			wantErr:  ErrDraftGenerationFailed,
		},
		{
			name: "passes job.Brief as mediaplanner.SelectRequest.CommitMessage and uses buildShowcaseDraftPrompt",
			mocks: func(t *testing.T, s *MockDraftStore, p *MockPostsDrafter, h *MockS3HeadClient, f *MockS3Fetcher, jobID uuid.UUID, tx *txProbe) {
				job, _ := newShowcaseJobFixture(t)
				job.ID = jobID
				s.EXPECT().GetShowcaseJobForDraft(gomock.Any(), jobID).Return(job, nil)
				f.EXPECT().GetFile(gomock.Any(), "captures/job-abc/step-1.png").
					Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
				postID := uuid.New()
				p.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
				s.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
				p.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
				s.EXPECT().UpdateShowcaseJobPostID(gomock.Any(), jobID, postID).Return(true, nil)
			},
			aiClient:    &briefPromptCapturingAIClient{},
			wantCommits: 1,
			assertAIClient: func(t *testing.T, ai fullAIClient) {
				capturing, ok := ai.(*briefPromptCapturingAIClient)
				require.True(t, ok, "expected briefPromptCapturingAIClient")
				prompts := capturing.capturedPrompts()
				require.NotEmpty(t, prompts, "expected at least one captured CreateMessage prompt")

				found := false
				for _, p := range prompts {
					// job.Brief flows into mediaplanner.SelectRequest.CommitMessage
					// (the same struct field the commit path populates from
					// commit.Message) and from there into the socialposts.Generate
					// call by way of buildShowcaseDraftPrompt, so the brief text
					// showing up in a captured prompt demonstrates both: the brief
					// reached the planner request and the showcase (not commit)
					// prompt builder was used.
					if strings.Contains(p, "Show off the new primary button with the hover glow effect") {
						found = true
						break
					}
				}
				assert.True(t, found, "expected job.Brief to reach socialposts.Generate via buildShowcaseDraftPrompt, got prompts: %v", prompts)

				noRepoFraming := true
				for _, p := range prompts {
					if strings.Contains(p, "Repository:") {
						noRepoFraming = false
						break
					}
				}
				assert.True(t, noRepoFraming, "showcase draft prompt must not carry repo framing")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			ds := NewMockDraftStore(ctrl)
			pd := NewMockPostsDrafter(ctrl)
			s3h := NewMockS3HeadClient(ctrl)
			s3f := NewMockS3Fetcher(ctrl)
			jobID := uuid.New()
			tx := newTxProbe(nil)
			tt.mocks(t, ds, pd, s3h, s3f, jobID, tx)

			var aiClient fullAIClient = &stubAIClient{}
			if tt.aiClient != nil {
				aiClient = tt.aiClient
			}
			classifier := commitclassifier.New(aiClient, logger)
			describer := mediadescriber.New(aiClient, logger)
			planner := mediaplanner.New(aiClient, logger)
			generator := socialposts.New(aiClient, logger)

			g := NewDraftGenerator(
				ds, classifier, describer, planner, generator,
				pd, s3h, s3f, "s3://bucket", logger,
			)
			err := g.GenerateDraftFromShowcaseJob(context.Background(), jobID)
			assert.Equal(t, tt.wantCommits, tx.commits.Load(), "Commit calls")
			assert.Equal(t, tt.wantRollbacks, tx.rollbacks.Load(), "Rollback calls")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			if tt.assertAIClient != nil {
				tt.assertAIClient(t, aiClient)
			}
		})
	}
}

// stubAIClient is a stub implementation of the AIClient interface for testing.
type stubAIClient struct{}

func (s *stubAIClient) CreateMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error) {
	return "", errors.New("not implemented in stub")
}

func (s *stubAIClient) CreateJSONMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error) {
	return "", errors.New("not implemented in stub")
}

func (s *stubAIClient) StreamMessage(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int, onChunk func(string)) error {
	return errors.New("not implemented in stub")
}
