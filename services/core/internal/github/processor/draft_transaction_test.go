package processor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"meerkat/services/core/internal/infra/store"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestDraftGenerator_GenerateDraftFromCommit_LinkNotApplied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "link returns linked=false rolls back and returns ErrDraftGuardTripped"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			draftStore := NewMockDraftStore(ctrl)
			posts := NewMockPostsDrafter(ctrl)
			s3Head := NewMockS3HeadClient(ctrl)
			s3Fetch := NewMockS3Fetcher(ctrl)
			tx := newTxProbe(nil)

			commitID := expectStorybookDraftPipeline(t, draftStore, s3Head, s3Fetch)
			postID := uuid.New()
			posts.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
			draftStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
			posts.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
			draftStore.EXPECT().UpdateGitHubCommitPostID(gomock.Any(), commitID, postID).Return(false, nil)
			// No SetPostCaptureMediaIDs expectation: a rolled-back draft has no pool to write.

			g := newTestDraftGenerator(t, &componentPromptCapturingAIClient{}, draftStore, posts, s3Head, s3Fetch)
			err := g.GenerateDraftFromCommit(context.Background(), commitID)

			require.ErrorIs(t, err, ErrDraftGuardTripped)
			assert.NotErrorIs(t, err, ErrDraftGenerationFailed)
			assert.Equal(t, int32(1), tx.rollbacks.Load(), "Rollback calls")
			assert.Equal(t, int32(0), tx.commits.Load(), "Commit calls")
		})
	}
}

func TestDraftGenerator_GenerateDraftFromCommit_TransientLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		mocks         func(t *testing.T, draftStore *MockDraftStore)
		wantTransient bool
	}{
		{
			name: "commit load database error is transient",
			mocks: func(t *testing.T, draftStore *MockDraftStore) {
				draftStore.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).
					Return(store.GitHubCommitForDraft{}, errors.New("connection reset"))
			},
			wantTransient: true,
		},
		{
			name: "commit not found is not transient",
			mocks: func(t *testing.T, draftStore *MockDraftStore) {
				draftStore.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).
					Return(store.GitHubCommitForDraft{}, fmt.Errorf("get commit: %w", store.ErrNotFound))
			},
			wantTransient: false,
		},
		{
			name: "platform connection list failure is transient",
			mocks: func(t *testing.T, draftStore *MockDraftStore) {
				commit, accountID := newDraftFixture(t)
				draftStore.EXPECT().GetGitHubCommitForDraft(gomock.Any(), gomock.Any()).Return(commit, nil)
				draftStore.EXPECT().ListPlatformConnectionsByAccount(gomock.Any(), accountID).
					Return(nil, errors.New("connection reset"))
			},
			wantTransient: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			draftStore := NewMockDraftStore(ctrl)
			tt.mocks(t, draftStore)

			g := newTestDraftGenerator(t, &stubAIClient{}, draftStore, NewMockPostsDrafter(ctrl), NewMockS3HeadClient(ctrl), NewMockS3Fetcher(ctrl))
			err := g.GenerateDraftFromCommit(context.Background(), uuid.New())

			require.ErrorIs(t, err, ErrDraftGenerationFailed)
			if tt.wantTransient {
				assert.ErrorIs(t, err, ErrGenerationTransient)
			} else {
				assert.NotErrorIs(t, err, ErrGenerationTransient)
			}
		})
	}
}

func TestDraftGenerator_GenerateDraftFromShowcaseJob_LinkNotApplied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "link returns linked=false rolls back, returns ErrDraftGuardTripped and does not fail the job"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			draftStore := NewMockDraftStore(ctrl)
			posts := NewMockPostsDrafter(ctrl)
			s3Fetch := NewMockS3Fetcher(ctrl)
			tx := newTxProbe(nil)

			job, _ := newShowcaseJobFixture(t)
			postID := uuid.New()
			draftStore.EXPECT().GetShowcaseJobForDraft(gomock.Any(), job.ID).Return(job, nil)
			s3Fetch.EXPECT().GetFile(gomock.Any(), "captures/job-abc/step-1.png").
				Return(io.NopCloser(strings.NewReader("fake-png-bytes")), "image/png", nil)
			posts.EXPECT().GenerateTitle(gomock.Any(), gomock.Any()).Return("Generated title")
			draftStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
			posts.EXPECT().SaveDraft(gomock.Any(), gomock.Any()).Return(store.Post{ID: postID}, nil)
			draftStore.EXPECT().UpdateShowcaseJobPostID(gomock.Any(), job.ID, postID).Return(false, nil)
			// No UpdateShowcaseJobFailed expectation: a second delivery is not a failure of the job.

			g := newTestDraftGenerator(t, &briefPromptCapturingAIClient{}, draftStore, posts, NewMockS3HeadClient(ctrl), s3Fetch)
			err := g.GenerateDraftFromShowcaseJob(context.Background(), job.ID)

			require.ErrorIs(t, err, ErrDraftGuardTripped)
			assert.NotErrorIs(t, err, ErrDraftGenerationFailed)
			assert.Equal(t, int32(1), tx.rollbacks.Load(), "Rollback calls")
			assert.Equal(t, int32(0), tx.commits.Load(), "Commit calls")
		})
	}
}

func TestDraftGenerator_GenerateDraftFromShowcaseJob_TransientLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		loadErr       error
		wantTransient bool
	}{
		{name: "job load database error is transient", loadErr: errors.New("connection reset"), wantTransient: true},
		{name: "job not found is not transient", loadErr: fmt.Errorf("get job: %w", store.ErrNotFound), wantTransient: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			draftStore := NewMockDraftStore(ctrl)
			draftStore.EXPECT().GetShowcaseJobForDraft(gomock.Any(), gomock.Any()).
				Return(store.ShowcaseJobForDraft{}, tt.loadErr)

			g := newTestDraftGenerator(t, &stubAIClient{}, draftStore, NewMockPostsDrafter(ctrl), NewMockS3HeadClient(ctrl), NewMockS3Fetcher(ctrl))
			err := g.GenerateDraftFromShowcaseJob(context.Background(), uuid.New())

			require.ErrorIs(t, err, ErrDraftGenerationFailed)
			if tt.wantTransient {
				assert.ErrorIs(t, err, ErrGenerationTransient)
			} else {
				assert.NotErrorIs(t, err, ErrGenerationTransient)
			}
		})
	}
}
