package processor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/clients/aiclient"
	"meerkat/services/core/internal/infra/store"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const blogResponseJSON = `{"title":"Ship the blog pipeline","content":"# Ship the blog pipeline\n\nBody.","excerpt":"Short.","seo_title":"Ship","meta_description":"Meta","keywords":["blog"],"og_title":"Ship","og_description":"OG"}`

func TestBlogDraftGenerator_GenerateBlogFromCommit_LinkNotApplied(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name string
	}{
		{name: "link returns linked=false rolls back and returns ErrBlogGuardTripped"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			blogStore := NewMockBlogDraftStore(ctrl)
			diffFetcher := NewMockGitHubDiffFetcher(ctrl)
			s3Fetch := NewMockS3Fetcher(ctrl)
			aiStub := &mockAIClient{}
			tx := newTxProbe(nil)

			commit := newCommitForBlog(t)
			blogPostID := uuid.New()
			blogStore.EXPECT().GetGitHubCommitForBlog(gomock.Any(), gomock.Any()).Return(commit, nil)
			diffFetcher.EXPECT().GetCommitDiff(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("diff", nil)
			for _, key := range []string{"captures/xyz/step-1.png", "captures/xyz/step-2.png"} {
				s3Fetch.EXPECT().GetFile(gomock.Any(), key).Return(io.NopCloser(bytes.NewReader([]byte("ok"))), "image/png", nil)
			}
			aiStub.createFn = func(context.Context, string, []aiclient.Message, int) (string, error) { return blogResponseJSON, nil }
			blogStore.EXPECT().BeginTx(gomock.Any()).DoAndReturn(tx.begin)
			blogStore.EXPECT().GetBlogPostBySlug(gomock.Any(), commit.AccountID, "ship-the-blog-pipeline").Return(store.BlogPost{}, store.ErrNotFound)
			blogStore.EXPECT().CreateBlogPost(gomock.Any(), gomock.Any()).Return(store.BlogPost{ID: blogPostID, AccountID: commit.AccountID}, nil)
			blogStore.EXPECT().UpdateGitHubCommitBlogPostID(gomock.Any(), commit.ID, blogPostID).Return(false, nil)

			g := NewBlogDraftGenerator(blogStore, aiAdapter{m: aiStub}, s3Fetch, diffFetcher, logger)
			err := g.GenerateBlogFromCommit(context.Background(), commit.ID)

			require.ErrorIs(t, err, ErrBlogGuardTripped)
			assert.NotErrorIs(t, err, ErrBlogGenerationFailed)
			assert.Equal(t, int32(1), tx.rollbacks.Load(), "Rollback calls")
			assert.Equal(t, int32(0), tx.commits.Load(), "Commit calls")
		})
	}
}

func TestBlogDraftGenerator_GenerateBlogFromCommit_TransientLoad(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()

	tests := []struct {
		name          string
		loadErr       error
		wantTransient bool
	}{
		{name: "commit load database error is transient", loadErr: errors.New("connection reset"), wantTransient: true},
		{name: "commit not found is not transient", loadErr: fmt.Errorf("get commit: %w", store.ErrNotFound), wantTransient: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			blogStore := NewMockBlogDraftStore(ctrl)
			blogStore.EXPECT().GetGitHubCommitForBlog(gomock.Any(), gomock.Any()).Return(store.GitHubCommitForBlog{}, tt.loadErr)

			g := NewBlogDraftGenerator(blogStore, aiAdapter{m: &mockAIClient{}}, NewMockS3Fetcher(ctrl), NewMockGitHubDiffFetcher(ctrl), logger)
			err := g.GenerateBlogFromCommit(context.Background(), uuid.New())

			require.ErrorIs(t, err, ErrBlogGenerationFailed)
			if tt.wantTransient {
				assert.ErrorIs(t, err, ErrGenerationTransient)
			} else {
				assert.NotErrorIs(t, err, ErrGenerationTransient)
			}
		})
	}
}
