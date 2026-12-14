//go:build integration

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"meerkat/platform/observability"
	"meerkat/services/core/internal/ai/commitclassifier"
	"meerkat/services/core/internal/ai/mediadescriber"
	"meerkat/services/core/internal/ai/mediaplanner"
	"meerkat/services/core/internal/ai/socialposts"
	githubprocessor "meerkat/services/core/internal/github/processor"
	"meerkat/services/core/internal/infra/clients/aiclient"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/outbox"
	postsprocessor "meerkat/services/core/internal/posts/processor"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDraftGeneration_PathA exercises the full Path A wiring from commit to draft post.
// It constructs mocked AI clients and verifies that GenerateDraftFromCommit:
// 1. Classifies the commit as worthwhile
// 2. Describes captured media (video + image)
// 3. Plans which media to keep and post mode
// 4. Generates social posts
// 5. Saves a draft post with platform-specific variants
// 6. Links the commit back to the post.
func TestDraftGeneration_PathA(t *testing.T) {
	t.Parallel()
	c := testClient(t)
	ctx := context.Background()

	tests := []struct {
		name string
		// setup creates fixtures and returns commitID
		setup func(t *testing.T) uuid.UUID
		// assert checks DB state post-generation
		assert func(t *testing.T, commitID uuid.UUID, post store.Post, platformPosts []store.PlatformPost)
	}{
		{
			name: "happy path: classify worthwhile, describe media, plan thread mode, generate drafts for x platform",
			setup: func(t *testing.T) uuid.UUID {
				// Seed: user -> account -> github connection -> repo -> commit
				user := seedUserWithAccount(t, c.Store)
				conn := seedGitHubConnection(t, c.Store, user.UserID)

				// Add an active X platform connection for the account so drafts will be generated for it.
				_, err := c.Store.GetDB().ExecContext(ctx,
					`INSERT INTO platform_connections (id, account_id, platform, platform_user_id, status, access_token, token_expires_at)
					 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
					uuid.New(), user.AccountID, "x", "test-user-"+uuid.New().String()[:8], "active", "fake-x-token", time.Now().Add(24*time.Hour))
				require.NoError(t, err)

				// Seed a repo and commit with capture_output containing 1 video + 1 image
				videoKey := "captures/video-" + uuid.New().String()[:8] + ".mp4"
				imageKey := "captures/image-" + uuid.New().String()[:8] + ".png"
				capturePayload := map[string]interface{}{
					"uploaded": []map[string]string{
						{"key": videoKey},
						{"key": imageKey},
					},
				}
				payload, err := json.Marshal(capturePayload)
				require.NoError(t, err)

				// Create repo + commit directly via DB since seedGitHubCommit is basic
				ghRepoID := int64(2000000000) + int64(uuid.New().ID())
				defaultBranch := "main"
				repo, err := c.Store.CreateGitHubRepo(ctx, conn.ID, ghRepoID, "testowner", "my-repo", &defaultBranch, nil, "hook-secret")
				require.NoError(t, err)

				commitID := uuid.New()
				sha := "sha-" + uuid.New().String()
				_, err = c.Store.GetDB().ExecContext(ctx,
					`INSERT INTO github_commits (id, repo_id, sha, message, pushed_at, capture_output)
					 VALUES ($1, $2, $3, $4, $5, $6)`,
					commitID, repo.ID, sha, "feat: add new editor feature", time.Now().UTC(), payload)
				require.NoError(t, err)

				return commitID
			},
			assert: func(t *testing.T, commitID uuid.UUID, post store.Post, platformPosts []store.PlatformPost) {
				// Verify post was created
				assert.NotEqual(t, uuid.Nil, post.ID)
				assert.NotEmpty(t, post.Content)

				// Verify commit was linked to the post
				commit, err := c.Store.GetDB().QueryContext(ctx, `SELECT post_id FROM github_commits WHERE id = $1`, commitID)
				require.NoError(t, err)
				defer commit.Close()
				require.True(t, commit.Next())
				var postID *uuid.UUID
				err = commit.Scan(&postID)
				require.NoError(t, err)
				assert.NotNil(t, postID)
				assert.Equal(t, post.ID, *postID)

				// Verify platform posts were created (for X)
				assert.NotEmpty(t, platformPosts, "should have platform posts for X")
				xPost := platformPosts[0]
				assert.Equal(t, "x", xPost.Platform)
				// Platform posts start with 'pending' status
				assert.Equal(t, store.PlatformPostStatusPending, xPost.Status)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Create fixtures
			commitID := tt.setup(t)

			// Set up fake AI client
			logger := observability.NewLogger()
			fakeAI := newFakeAIClient()

			// Create the AI packages using the fake client
			classifier := commitclassifier.New(fakeAI, logger)
			describer := mediadescriber.New(fakeAI, logger)
			planner := mediaplanner.New(fakeAI, logger)
			generator := socialposts.New(fakeAI, logger)

			// Create a simple in-process S3 fetcher mock
			fakeS3Fetcher := &fakeS3Fetcher{}

			// Create a simple in-process S3 head mock
			fakeS3Head := &fakeS3Head{}

			// Create a real posts processor (not mocked) for the integration test
			writer := outbox.NewWriter(c.Store, logger)
			postsProc := postsprocessor.New(c.Store, writer, logger)

			// Construct the DraftGenerator
			draftGen := githubprocessor.NewDraftGenerator(
				c.Store,
				classifier,
				describer,
				planner,
				generator,
				&postsProc,
				fakeS3Head,
				fakeS3Fetcher,
				"test-bucket",
				logger,
			)

			// Execute the main flow
			err := draftGen.GenerateDraftFromCommit(ctx, commitID)
			require.NoError(t, err, "GenerateDraftFromCommit should succeed")

			// Retrieve the created post and platform posts from the DB
			commit, err := c.Store.GetGitHubCommitForDraft(ctx, commitID)
			require.NoError(t, err)
			require.NotNil(t, commit.PostID, "commit.PostID should be set")

			post, err := c.Store.GetPostByID(ctx, commit.AccountID, *commit.PostID)
			require.NoError(t, err)

			// Retrieve platform posts for the generated post via the store
			platformPosts, err := c.Store.GetPlatformPostsByPostID(ctx, post.ID)
			require.NoError(t, err)

			// Run assertions
			tt.assert(t, commitID, post, platformPosts)
		})
	}
}

const concurrentDeliveries = 2

// deliverConcurrently runs deliver in one goroutine for each delivery and returns the errors in call order.
func deliverConcurrently(deliveries int, deliver func() error) []error {
	deliveryErrors := make([]error, deliveries)
	var wg sync.WaitGroup
	for i := 0; i < deliveries; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			deliveryErrors[i] = deliver()
		}()
	}
	wg.Wait()
	return deliveryErrors
}

// requireOneSavedOneGuarded fails unless exactly one delivery returned nil and
// every other delivery returned the guard sentinel.
func requireOneSavedOneGuarded(t *testing.T, deliveryErrors []error, guard error) {
	t.Helper()
	saved := 0
	for _, deliveryErr := range deliveryErrors {
		if deliveryErr == nil {
			saved++
			continue
		}
		require.ErrorIs(t, deliveryErr, guard)
	}
	require.Equal(t, 1, saved, "exactly one delivery must save the output, got errors %v", deliveryErrors)
}

func countRowsForAccount(t *testing.T, s *store.Store, table string, accountID uuid.UUID) int {
	t.Helper()
	var rowCount int
	err := s.GetDB().GetContext(context.Background(), &rowCount,
		fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE account_id = $1`, table), accountID)
	require.NoError(t, err)
	return rowCount
}

func seedCommitCaptureOutput(t *testing.T, s *store.Store, commitID uuid.UUID, captureOutput map[string]any) {
	t.Helper()
	payload, err := json.Marshal(captureOutput)
	require.NoError(t, err)
	_, err = s.GetDB().ExecContext(context.Background(),
		`UPDATE github_commits SET capture_output = $2 WHERE id = $1`, commitID, payload)
	require.NoError(t, err)
}

func seedActiveXConnection(t *testing.T, s *store.Store, accountID uuid.UUID) {
	t.Helper()
	_, err := s.GetDB().ExecContext(context.Background(),
		`INSERT INTO platform_connections (id, account_id, platform, platform_user_id, status, access_token, token_expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.New(), accountID, "x", "test-user-"+uuid.New().String()[:8], "active", "fake-x-token", time.Now().Add(24*time.Hour))
	require.NoError(t, err)
}

// newBarrierDraftGenerator builds the generator of TestDraftGeneration_PathA
// over a fake AI client that holds each call until both deliveries arrive.
func newBarrierDraftGenerator(t *testing.T, c *Client, barrier *aiBarrier) *githubprocessor.DraftGenerator {
	t.Helper()
	logger := observability.NewLogger()
	fakeAI := newFakeAIClient()
	fakeAI.barrier = barrier

	writer := outbox.NewWriter(c.Store, logger)
	postsProc := postsprocessor.New(c.Store, writer, logger)
	draftGen := githubprocessor.NewDraftGenerator(
		c.Store,
		commitclassifier.New(fakeAI, logger),
		mediadescriber.New(fakeAI, logger),
		mediaplanner.New(fakeAI, logger),
		socialposts.New(fakeAI, logger),
		&postsProc,
		&fakeS3Head{},
		&fakeS3Fetcher{},
		"test-bucket",
		logger,
	)
	return &draftGen
}

// TestDraftGeneration_ConcurrentDeliveriesSaveOnePost shows that two deliveries
// of one commit event save one post and link it to the commit.
func TestDraftGeneration_ConcurrentDeliveriesSaveOnePost(t *testing.T) {
	t.Parallel()
	c := testClient(t)

	tests := []struct {
		name               string
		wantPlatformPosts  int
		wantPlatformOfPost string
	}{
		{name: "two concurrent deliveries save one post with the platform posts of one delivery", wantPlatformPosts: 1, wantPlatformOfPost: "x"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			user := seedUserWithAccount(t, c.Store)
			conn := seedGitHubConnection(t, c.Store, user.UserID)
			seedActiveXConnection(t, c.Store, user.AccountID)
			commit := seedGitHubCommit(t, c.Store, conn.ID)
			seedCommitCaptureOutput(t, c.Store, commit.ID, map[string]any{
				"uploaded": []map[string]string{
					{"key": "captures/video-" + uuid.New().String()[:8] + ".mp4"},
					{"key": "captures/image-" + uuid.New().String()[:8] + ".png"},
				},
			})
			barrier := newAIBarrier(concurrentDeliveries, 10*time.Second)
			draftGen := newBarrierDraftGenerator(t, c, barrier)

			deliveryErrors := deliverConcurrently(concurrentDeliveries, func() error {
				return draftGen.GenerateDraftFromCommit(ctx, commit.ID)
			})

			require.GreaterOrEqual(t, barrier.Arrivals(), concurrentDeliveries, "both deliveries must reach the barrier")
			requireOneSavedOneGuarded(t, deliveryErrors, githubprocessor.ErrDraftGuardTripped)
			assert.Equal(t, 1, countRowsForAccount(t, c.Store, "posts", user.AccountID))
			linkedCommit, err := c.Store.GetGitHubCommitForDraft(ctx, commit.ID)
			require.NoError(t, err)
			require.NotNil(t, linkedCommit.PostID)
			platformPosts, err := c.Store.GetPlatformPostsByPostID(ctx, *linkedCommit.PostID)
			require.NoError(t, err)
			require.Len(t, platformPosts, tt.wantPlatformPosts)
			assert.Equal(t, tt.wantPlatformOfPost, platformPosts[0].Platform)
		})
	}
}

// fakeDiffFetcher returns one fixed diff for every commit.
type fakeDiffFetcher struct{}

func (fakeDiffFetcher) GetCommitDiff(ctx context.Context, token, owner, name, sha string) (string, error) {
	return "diff --git a/main.go b/main.go\n+added line", nil
}

// TestBlogGeneration_ConcurrentDeliveriesSaveOneBlogPost shows that two
// deliveries of one commit event save one blog post and link it to the commit.
func TestBlogGeneration_ConcurrentDeliveriesSaveOneBlogPost(t *testing.T) {
	t.Parallel()
	c := testClient(t)

	tests := []struct {
		name string
	}{
		{name: "two concurrent deliveries save one blog post"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			user := seedUserWithAccount(t, c.Store)
			conn := seedGitHubConnection(t, c.Store, user.UserID)
			commit := seedGitHubCommit(t, c.Store, conn.ID)
			seedCommitCaptureOutput(t, c.Store, commit.ID, map[string]any{"uploaded": []map[string]string{}})

			// Each call returns its own title, so the two blog posts never share a slug.
			barrier := newAIBarrier(concurrentDeliveries, 10*time.Second)
			fakeAI := &fakeAIClient{
				barrier: barrier,
				CreateJSONMessageFn: func(ctx context.Context, sys string, msgs []aiclient.Message, max int) (string, error) {
					return fmt.Sprintf(`{"title": "Concurrent blog %s", "content": "# Concurrent blog\n\nBody."}`, uuid.New().String()[:8]), nil
				},
			}
			blogGen := githubprocessor.NewBlogDraftGenerator(c.Store, fakeAI, nil, fakeDiffFetcher{}, observability.NewLogger())

			deliveryErrors := deliverConcurrently(concurrentDeliveries, func() error {
				return blogGen.GenerateBlogFromCommit(ctx, commit.ID)
			})

			require.GreaterOrEqual(t, barrier.Arrivals(), concurrentDeliveries, "both deliveries must reach the barrier")
			requireOneSavedOneGuarded(t, deliveryErrors, githubprocessor.ErrBlogGuardTripped)
			assert.Equal(t, 1, countRowsForAccount(t, c.Store, "blog_posts", user.AccountID))
			var linkedBlogPostID *uuid.UUID
			require.NoError(t, c.Store.GetDB().GetContext(ctx, &linkedBlogPostID,
				`SELECT blog_post_id FROM github_commits WHERE id = $1`, commit.ID))
			require.NotNil(t, linkedBlogPostID)
			var blogPostCount int
			require.NoError(t, c.Store.GetDB().GetContext(ctx, &blogPostCount,
				`SELECT COUNT(*) FROM blog_posts WHERE id = $1 AND account_id = $2`, *linkedBlogPostID, user.AccountID))
			assert.Equal(t, 1, blogPostCount)
		})
	}
}

// TestShowcaseDraft_ConcurrentDeliveriesSaveOnePost shows that two deliveries
// of one showcase job save one post and mark the job done.
func TestShowcaseDraft_ConcurrentDeliveriesSaveOnePost(t *testing.T) {
	t.Parallel()
	c := testClient(t)

	tests := []struct {
		name       string
		wantStatus string
	}{
		{name: "two concurrent deliveries save one post and finish the job", wantStatus: "done"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			user := seedUserWithAccount(t, c.Store)
			job, err := c.Store.CreateShowcaseJob(ctx, store.CreateShowcaseJobParams{
				AccountID:     user.AccountID,
				Brief:         "A dialog that traps focus",
				ComponentName: "FocusDialog",
				StoryIDs:      []string{"focus-dialog--default"},
			})
			require.NoError(t, err)
			captureOutput, err := json.Marshal(map[string]any{
				"uploaded": []map[string]string{
					{"key": "captures/video-" + uuid.New().String()[:8] + ".mp4"},
					{"key": "captures/image-" + uuid.New().String()[:8] + ".png"},
				},
			})
			require.NoError(t, err)
			require.NoError(t, c.Store.UpdateShowcaseJobCapture(ctx, job.ID, captureOutput))
			barrier := newAIBarrier(concurrentDeliveries, 10*time.Second)
			draftGen := newBarrierDraftGenerator(t, c, barrier)

			deliveryErrors := deliverConcurrently(concurrentDeliveries, func() error {
				return draftGen.GenerateDraftFromShowcaseJob(ctx, job.ID)
			})

			require.GreaterOrEqual(t, barrier.Arrivals(), concurrentDeliveries, "both deliveries must reach the barrier")
			requireOneSavedOneGuarded(t, deliveryErrors, githubprocessor.ErrDraftGuardTripped)
			assert.Equal(t, 1, countRowsForAccount(t, c.Store, "posts", user.AccountID))
			var savedJob store.ShowcaseJobForDraft
			savedJob, err = c.Store.GetShowcaseJobForDraft(ctx, job.ID)
			require.NoError(t, err)
			require.NotNil(t, savedJob.PostID)
			assert.Equal(t, tt.wantStatus, savedJob.Status)
			linkedPost, err := c.Store.GetPostByID(ctx, user.AccountID, *savedJob.PostID)
			require.NoError(t, err)
			assert.Equal(t, user.AccountID, linkedPost.AccountID)
		})
	}
}

// fakeS3Fetcher implements the S3Fetcher interface for testing
type fakeS3Fetcher struct{}

func (f *fakeS3Fetcher) GetFile(ctx context.Context, key string) (io.ReadCloser, string, error) {
	// Return fake media data
	fakeData := []byte("fake-video-or-image-data")
	mimeType := "application/octet-stream"
	if len(key) > 4 && key[len(key)-4:] == ".png" {
		mimeType = "image/png"
	} else if len(key) > 4 && key[len(key)-4:] == ".mp4" {
		mimeType = "video/mp4"
	}
	return io.NopCloser(bytes.NewReader(fakeData)), mimeType, nil
}

// fakeS3Head implements the S3HeadClient interface for testing
type fakeS3Head struct{}

func (f *fakeS3Head) HeadObject(ctx context.Context, key string) (int64, string, error) {
	contentType := "application/octet-stream"
	if len(key) > 4 && key[len(key)-4:] == ".png" {
		contentType = "image/png"
	} else if len(key) > 4 && key[len(key)-4:] == ".mp4" {
		contentType = "video/mp4"
	}
	return 1024, contentType, nil
}
