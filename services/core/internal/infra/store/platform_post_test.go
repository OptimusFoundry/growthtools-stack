package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createTestPost is a helper that creates an account and a post, returning both IDs.
func createTestPost(t *testing.T, s *Store) (accountID, postID uuid.UUID) {
	t.Helper()
	accountID = createTestAccount(t, s)
	ctx := context.Background()

	post, err := s.CreatePost(ctx, CreatePostParams{
		AccountID:   accountID,
		Content:     "parent post " + uuid.New().String()[:8],
		ContentType: ContentTypeText,
		Status:      PostStatusDraft,
		Source:      PostSourceManual,
	})
	require.NoError(t, err)
	return accountID, post.ID
}

func TestCreatePlatformPost(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	_, postID := createTestPost(t, s)
	ctx := context.Background()

	content := "platform-specific content"
	pp, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
		PostID:   postID,
		Platform: PlatformX,
		Content:  &content,
	})
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, pp.ID)
	assert.Equal(t, postID, pp.PostID)
	assert.Equal(t, PlatformX, pp.Platform)
	assert.Equal(t, PlatformPostStatusPending, pp.Status)
	assert.Equal(t, &content, pp.Content)
}

func TestGetPlatformPostsByPostID(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	_, postID := createTestPost(t, s)
	ctx := context.Background()

	// Create two platform posts for the same post
	for _, platform := range []string{PlatformX, PlatformLinkedIn} {
		_, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID,
			Platform: platform,
		})
		require.NoError(t, err)
	}

	posts, err := s.GetPlatformPostsByPostID(ctx, postID)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(posts), 2)

	// Empty for non-existent post
	posts, err = s.GetPlatformPostsByPostID(ctx, uuid.New())
	require.NoError(t, err)
	assert.Empty(t, posts)
}

func TestGetPlatformPostByID(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	_, postID := createTestPost(t, s)
	ctx := context.Background()

	created, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
		PostID:   postID,
		Platform: PlatformBlueSky,
	})
	require.NoError(t, err)

	got, err := s.GetPlatformPostByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, got.ID)
	assert.Equal(t, PlatformBlueSky, got.Platform)

	// Not found
	_, err = s.GetPlatformPostByID(ctx, uuid.New())
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestUpdatePlatformPostStatus(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	_, postID := createTestPost(t, s)
	ctx := context.Background()

	created, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
		PostID:   postID,
		Platform: PlatformX,
	})
	require.NoError(t, err)

	platformPostID := "x-post-12345"
	now := time.Now().UTC()
	attemptCount := 1
	err = s.UpdatePlatformPostStatus(ctx, created.ID, PlatformPostStatusPublished, &platformPostID, &now, nil, &attemptCount, nil, &now)
	require.NoError(t, err)

	got, err := s.GetPlatformPostByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, PlatformPostStatusPublished, got.Status)
	assert.Equal(t, &platformPostID, got.PlatformPostID)
	assert.NotNil(t, got.PublishedAt)
	assert.Equal(t, 1, got.AttemptCount)

	// Test error case with retry
	errMsg := "rate limit exceeded"
	attemptCount = 1
	retryAt := time.Now().Add(1 * time.Minute)
	err = s.UpdatePlatformPostStatus(ctx, created.ID, PlatformPostStatusFailed, nil, nil, &errMsg, &attemptCount, &retryAt, &now)
	require.NoError(t, err)

	got, err = s.GetPlatformPostByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, PlatformPostStatusFailed, got.Status)
	assert.Equal(t, &errMsg, got.ErrorMessage)
	assert.NotNil(t, got.NextRetryAt)

	// Not found
	err = s.UpdatePlatformPostStatus(ctx, uuid.New(), PlatformPostStatusPublished, nil, nil, nil, nil, nil, nil)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestUpdatePlatformPostEngagement(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	_, postID := createTestPost(t, s)
	ctx := context.Background()

	created, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
		PostID:   postID,
		Platform: PlatformLinkedIn,
	})
	require.NoError(t, err)

	engagement := JSONB{"likes": float64(42), "comments": float64(5), "shares": float64(3)}
	err = s.UpdatePlatformPostEngagement(ctx, created.ID, engagement)
	require.NoError(t, err)

	got, err := s.GetPlatformPostByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, float64(42), got.Engagement["likes"])

	// Not found
	err = s.UpdatePlatformPostEngagement(ctx, uuid.New(), JSONB{"likes": float64(1)})
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestGetPublishedPlatformPostsForAnalytics(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	ctx := context.Background()

	// Test 1: returns_published_posts_within_window
	t.Run("returns_published_posts_within_window", func(t *testing.T) {
		t.Parallel()
		accountID := createTestAccount(t, s)

		postID1, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "post 1 " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		postID2, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "post 2 " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		postID3, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "post 3 " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		postID4, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "post 4 " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		// Create platform posts on X, Threads, BlueSky (should be included)
		pp1, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID1.ID,
			Platform: PlatformX,
		})
		require.NoError(t, err)

		pp2, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID2.ID,
			Platform: PlatformThreads,
		})
		require.NoError(t, err)

		pp3, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID3.ID,
			Platform: PlatformBlueSky,
		})
		require.NoError(t, err)

		// Create platform post on LinkedIn (should be excluded)
		pp4, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID4.ID,
			Platform: PlatformLinkedIn,
		})
		require.NoError(t, err)

		publishedTime := time.Now().Add(-1 * time.Hour)
		platformPostID1 := "x_post_" + uuid.New().String()[:8]
		platformPostID2 := "threads_post_" + uuid.New().String()[:8]
		platformPostID3 := "bluesky_post_" + uuid.New().String()[:8]
		platformPostID4 := "linkedin_post_" + uuid.New().String()[:8]

		// Mark platform posts as published
		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, platform_post_id=$3, published_at=$4, updated_at=NOW() WHERE id=$1`,
			pp1.ID, PlatformPostStatusPublished, platformPostID1, publishedTime,
		)
		require.NoError(t, err)

		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, platform_post_id=$3, published_at=$4, updated_at=NOW() WHERE id=$1`,
			pp2.ID, PlatformPostStatusPublished, platformPostID2, publishedTime,
		)
		require.NoError(t, err)

		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, platform_post_id=$3, published_at=$4, updated_at=NOW() WHERE id=$1`,
			pp3.ID, PlatformPostStatusPublished, platformPostID3, publishedTime,
		)
		require.NoError(t, err)

		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, platform_post_id=$3, published_at=$4, updated_at=NOW() WHERE id=$1`,
			pp4.ID, PlatformPostStatusPublished, platformPostID4, publishedTime,
		)
		require.NoError(t, err)

		cutoff := time.Now().Add(-2 * time.Hour)
		got, err := s.GetPublishedPlatformPostsForAnalytics(ctx, cutoff)

		require.NoError(t, err)
		assert.NotNil(t, got)

		// Filter to only results from this account
		filtered := make([]RetryablePlatformPost, 0)
		for _, p := range got {
			if p.AccountID == accountID {
				filtered = append(filtered, p)
			}
		}

		assert.Equal(t, 3, len(filtered), "should have 3 results (X, Threads, BlueSky but not LinkedIn)")

		platforms := make(map[string]bool)
		for _, p := range filtered {
			platforms[p.Platform] = true
		}
		assert.True(t, platforms[PlatformX], "should include X")
		assert.True(t, platforms[PlatformThreads], "should include Threads")
		assert.True(t, platforms[PlatformBlueSky], "should include BlueSky")
		assert.False(t, platforms[PlatformLinkedIn], "should exclude LinkedIn")
	})

	// Test 2: excludes_posts_older_than_7_days
	t.Run("excludes_posts_older_than_7_days", func(t *testing.T) {
		t.Parallel()
		accountID := createTestAccount(t, s)

		postID, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "old post " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		pp, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID.ID,
			Platform: PlatformX,
		})
		require.NoError(t, err)

		// Published 8 days ago
		publishedTime := time.Now().Add(-8 * 24 * time.Hour)
		platformPostID := "old_" + uuid.New().String()[:8]

		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, platform_post_id=$3, published_at=$4, updated_at=NOW() WHERE id=$1`,
			pp.ID, PlatformPostStatusPublished, platformPostID, publishedTime,
		)
		require.NoError(t, err)

		cutoff := time.Now().Add(-7 * 24 * time.Hour)
		got, err := s.GetPublishedPlatformPostsForAnalytics(ctx, cutoff)

		require.NoError(t, err)
		assert.NotNil(t, got)

		// Filter to only results from this account
		filtered := make([]RetryablePlatformPost, 0)
		for _, p := range got {
			if p.AccountID == accountID {
				filtered = append(filtered, p)
			}
		}

		assert.Equal(t, 0, len(filtered), "should exclude posts older than 7 days")
	})

	// Test 3: excludes_null_platform_post_id
	t.Run("excludes_null_platform_post_id", func(t *testing.T) {
		t.Parallel()
		accountID := createTestAccount(t, s)

		postID, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "post without platform_post_id " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		pp, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID.ID,
			Platform: PlatformX,
		})
		require.NoError(t, err)

		// Published 3 days ago, but no platform_post_id
		publishedTime := time.Now().Add(-3 * 24 * time.Hour)

		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, published_at=$3, updated_at=NOW() WHERE id=$1`,
			pp.ID, PlatformPostStatusPublished, publishedTime,
		)
		require.NoError(t, err)

		cutoff := time.Now().Add(-4 * 24 * time.Hour)
		got, err := s.GetPublishedPlatformPostsForAnalytics(ctx, cutoff)

		require.NoError(t, err)
		assert.NotNil(t, got)

		// Filter to only results from this account
		filtered := make([]RetryablePlatformPost, 0)
		for _, p := range got {
			if p.AccountID == accountID {
				filtered = append(filtered, p)
			}
		}

		assert.Equal(t, 0, len(filtered), "should exclude posts with NULL platform_post_id")
	})

	// Test 4: excludes_soft_deleted_parent
	t.Run("excludes_soft_deleted_parent", func(t *testing.T) {
		t.Parallel()
		accountID := createTestAccount(t, s)

		postID, err := s.CreatePost(ctx, CreatePostParams{
			AccountID:   accountID,
			Content:     "post to delete " + uuid.New().String()[:8],
			ContentType: ContentTypeText,
			Status:      PostStatusPublished,
			Source:      PostSourceManual,
		})
		require.NoError(t, err)

		pp, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{
			PostID:   postID.ID,
			Platform: PlatformX,
		})
		require.NoError(t, err)

		publishedTime := time.Now().Add(-3 * 24 * time.Hour)
		platformPostID := "deleted_" + uuid.New().String()[:8]

		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE platform_posts SET status=$2, platform_post_id=$3, published_at=$4, updated_at=NOW() WHERE id=$1`,
			pp.ID, PlatformPostStatusPublished, platformPostID, publishedTime,
		)
		require.NoError(t, err)

		// Soft delete the parent post
		_, err = s.GetDB().ExecContext(ctx,
			`UPDATE posts SET deleted_at=NOW() WHERE id=$1`,
			postID.ID,
		)
		require.NoError(t, err)

		cutoff := time.Now().Add(-4 * 24 * time.Hour)
		got, err := s.GetPublishedPlatformPostsForAnalytics(ctx, cutoff)

		require.NoError(t, err)
		assert.NotNil(t, got)

		// Filter to only results from this account
		filtered := make([]RetryablePlatformPost, 0)
		for _, p := range got {
			if p.AccountID == accountID {
				filtered = append(filtered, p)
			}
		}

		assert.Equal(t, 0, len(filtered), "should exclude posts from deleted parent")
	})

	// Test 5: empty_result_is_non_nil
	t.Run("empty_result_is_non_nil", func(t *testing.T) {
		t.Parallel()
		accountID := createTestAccount(t, s)

		cutoff := time.Now().Add(-1 * time.Hour)
		got, err := s.GetPublishedPlatformPostsForAnalytics(ctx, cutoff)

		require.NoError(t, err)
		assert.NotNil(t, got, "result should be non-nil slice")

		// Filter to only results from this account
		filtered := make([]RetryablePlatformPost, 0)
		for _, p := range got {
			if p.AccountID == accountID {
				filtered = append(filtered, p)
			}
		}

		assert.Equal(t, 0, len(filtered), "should be empty for account with no published posts")
	})
}

// platformPostSeed sets the columns of a platform post row that a test needs in a given state.
type platformPostSeed struct {
	Status       string
	AttemptCount int
	MaxAttempts  int
	ErrorMessage *string
	NextRetryAt  *time.Time
	MediaHandle  string
	UpdatedAt    *time.Time
	Platform     string
}

// seedPlatformPost creates a platform post under postID and forces it into the seeded state.
func seedPlatformPost(t *testing.T, s *Store, postID uuid.UUID, seed platformPostSeed) PlatformPost {
	t.Helper()
	ctx := context.Background()

	platform := seed.Platform
	if platform == "" {
		platform = PlatformX
	}
	maxAttempts := seed.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = 3
	}
	created, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{PostID: postID, Platform: platform})
	require.NoError(t, err)

	var mediaHandle any
	if seed.MediaHandle != "" {
		mediaHandle = seed.MediaHandle
	}
	_, err = s.GetDB().ExecContext(ctx, `
UPDATE platform_posts
SET status = $2,
    attempt_count = $3,
    max_attempts = $4,
    error_message = $5,
    next_retry_at = $6,
    media_handle = $7,
    updated_at = COALESCE($8, updated_at)
WHERE id = $1`,
		created.ID, seed.Status, seed.AttemptCount, maxAttempts, seed.ErrorMessage, seed.NextRetryAt, mediaHandle, seed.UpdatedAt)
	require.NoError(t, err)

	seeded, err := s.GetPlatformPostByID(ctx, created.ID)
	require.NoError(t, err)
	return seeded
}

// createExtraPost adds another parent post to an existing account.
func createExtraPost(t *testing.T, s *Store, accountID uuid.UUID) uuid.UUID {
	t.Helper()
	post, err := s.CreatePost(context.Background(), CreatePostParams{
		AccountID:   accountID,
		Content:     "extra parent post " + uuid.New().String()[:8],
		ContentType: ContentTypeText,
		Status:      PostStatusDraft,
		Source:      PostSourceManual,
	})
	require.NoError(t, err)
	return post.ID
}

// runOverlappingClaims makes the first claim inside an open transaction and starts the second
// claim on the pool. The second claim must wait for the row lock, so it must not return before
// the commit. A method that reads the status first and writes later does not wait.
func runOverlappingClaims(t *testing.T, s *Store, claim func(ctx context.Context) (bool, error)) (firstClaimed, secondClaimed bool) {
	t.Helper()
	ctx := context.Background()

	txCtx, tx, err := s.BeginTx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	firstClaimed, err = claim(txCtx)
	require.NoError(t, err)

	type claimResult struct {
		claimed bool
		err     error
	}
	secondDone := make(chan claimResult, 1)
	go func() {
		claimed, claimErr := claim(ctx)
		secondDone <- claimResult{claimed: claimed, err: claimErr}
	}()

	select {
	case early := <-secondDone:
		t.Fatalf("the second claim returned before the first claim committed: claimed=%v err=%v", early.claimed, early.err)
	case <-time.After(100 * time.Millisecond):
	}

	require.NoError(t, tx.Commit())

	select {
	case second := <-secondDone:
		require.NoError(t, second.err)
		return firstClaimed, second.claimed
	case <-time.After(10 * time.Second):
		t.Fatal("the second claim did not return after the commit")
		return false, false
	}
}

func TestTransitionPlatformPost_ConcurrentClaims(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name string
		from string
		to   string
	}{
		{name: "pending to queued", from: PlatformPostStatusPending, to: PlatformPostStatusQueued},
		{name: "queued to uploading", from: PlatformPostStatusQueued, to: PlatformPostStatusUploading},
		{name: "uploading to awaiting_media", from: PlatformPostStatusUploading, to: PlatformPostStatusAwaitingMedia},
		{name: "uploading to media_ready", from: PlatformPostStatusUploading, to: PlatformPostStatusMediaReady},
		{name: "awaiting_media to media_ready", from: PlatformPostStatusAwaitingMedia, to: PlatformPostStatusMediaReady},
		{name: "media_ready to publishing", from: PlatformPostStatusMediaReady, to: PlatformPostStatusPublishing},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, postID := createTestPost(t, s)
			row := seedPlatformPost(t, s, postID, platformPostSeed{Status: tt.from})

			firstClaimed, secondClaimed := runOverlappingClaims(t, s, func(ctx context.Context) (bool, error) {
				_, claimed, err := s.TransitionPlatformPost(ctx, TransitionPlatformPostParams{ID: row.ID, From: tt.from, To: tt.to})
				return claimed, err
			})

			assert.True(t, firstClaimed, "the first claim wins")
			assert.False(t, secondClaimed, "the second claim loses")
			stored, err := s.GetPlatformPostByID(context.Background(), row.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.to, stored.Status)
		})
	}
}

func TestClaimPlatformPostForRetry_ConcurrentClaims(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name string
	}{
		{name: "one of two overlapping claims of a due failed row wins"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, postID := createTestPost(t, s)
			retryAt := time.Now().Add(-time.Minute)
			row := seedPlatformPost(t, s, postID, platformPostSeed{
				Status: PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &retryAt,
			})

			firstClaimed, secondClaimed := runOverlappingClaims(t, s, func(ctx context.Context) (bool, error) {
				_, claimed, err := s.ClaimPlatformPostForRetry(ctx, row.ID, time.Now())
				return claimed, err
			})

			assert.True(t, firstClaimed, "the first claim wins")
			assert.False(t, secondClaimed, "the second claim loses")
			stored, err := s.GetPlatformPostByID(context.Background(), row.ID)
			require.NoError(t, err)
			assert.Equal(t, PlatformPostStatusPublishing, stored.Status)
		})
	}
}

func TestTransitionPlatformPost(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	const handleOld = `{"container_id":"old"}`
	const handleNew = `{"container_id":"new"}`
	errMsg := "earlier failure"
	retryAt := time.Now().Add(time.Minute)

	tests := []struct {
		name         string
		seed         platformPostSeed
		unknownID    bool
		from         string
		to           string
		handle       json.RawMessage
		wantClaimed  bool
		wantStatus   string
		wantHandle   string // empty means a nil handle
		checkCleared bool   // the returned row has no error and no retry time, attempt_count 2
	}{
		{
			name:         "returns the updated row",
			seed:         platformPostSeed{Status: PlatformPostStatusPending, AttemptCount: 2, ErrorMessage: &errMsg, NextRetryAt: &retryAt},
			from:         PlatformPostStatusPending,
			to:           PlatformPostStatusQueued,
			wantClaimed:  true,
			wantStatus:   PlatformPostStatusQueued,
			checkCleared: true,
		},
		{
			name:        "stores a new handle",
			seed:        platformPostSeed{Status: PlatformPostStatusUploading},
			from:        PlatformPostStatusUploading,
			to:          PlatformPostStatusAwaitingMedia,
			handle:      json.RawMessage(handleNew),
			wantClaimed: true,
			wantStatus:  PlatformPostStatusAwaitingMedia,
			wantHandle:  handleNew,
		},
		{
			name:        "empty handle keeps the stored handle",
			seed:        platformPostSeed{Status: PlatformPostStatusAwaitingMedia, MediaHandle: handleOld},
			from:        PlatformPostStatusAwaitingMedia,
			to:          PlatformPostStatusMediaReady,
			handle:      nil,
			wantClaimed: true,
			wantStatus:  PlatformPostStatusMediaReady,
			wantHandle:  handleOld,
		},
		{
			name:        "handle update is refused after the row moved",
			seed:        platformPostSeed{Status: PlatformPostStatusMediaReady, MediaHandle: handleOld},
			from:        PlatformPostStatusAwaitingMedia,
			to:          PlatformPostStatusAwaitingMedia,
			handle:      json.RawMessage(handleNew),
			wantClaimed: false,
			wantStatus:  PlatformPostStatusMediaReady,
			wantHandle:  handleOld,
		},
		{
			name:        "unknown id is not claimed",
			unknownID:   true,
			from:        PlatformPostStatusPending,
			to:          PlatformPostStatusQueued,
			wantClaimed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			id := uuid.New()
			if !tt.unknownID {
				_, postID := createTestPost(t, s)
				id = seedPlatformPost(t, s, postID, tt.seed).ID
			}

			got, claimed, err := s.TransitionPlatformPost(ctx, TransitionPlatformPostParams{ID: id, From: tt.from, To: tt.to, MediaHandle: tt.handle})

			require.NoError(t, err)
			require.Equal(t, tt.wantClaimed, claimed)
			if !tt.wantClaimed {
				// Control: the same transition on a row in the expected state applies.
				_, controlPostID := createTestPost(t, s)
				control := seedPlatformPost(t, s, controlPostID, platformPostSeed{Status: tt.from})
				controlGot, controlClaimed, controlErr := s.TransitionPlatformPost(ctx, TransitionPlatformPostParams{ID: control.ID, From: tt.from, To: tt.to, MediaHandle: tt.handle})
				require.NoError(t, controlErr)
				require.True(t, controlClaimed, "a row in the expected state is claimed")
				assert.Equal(t, tt.to, controlGot.Status)
			}
			if tt.unknownID {
				assert.Equal(t, PlatformPost{}, got)
				return
			}
			stored, err := s.GetPlatformPostByID(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, stored.Status)
			if tt.wantHandle == "" {
				assert.Nil(t, stored.MediaHandle)
			} else {
				require.NotNil(t, stored.MediaHandle)
				assert.JSONEq(t, tt.wantHandle, string(*stored.MediaHandle))
			}
			if !tt.wantClaimed {
				assert.Equal(t, PlatformPost{}, got)
				return
			}
			assert.Equal(t, id, got.ID)
			assert.Equal(t, tt.wantStatus, got.Status)
			if tt.wantHandle != "" {
				require.NotNil(t, got.MediaHandle)
				assert.JSONEq(t, tt.wantHandle, string(*got.MediaHandle))
			}
			if tt.checkCleared {
				assert.Nil(t, got.ErrorMessage)
				assert.Nil(t, got.NextRetryAt)
				assert.Equal(t, 2, got.AttemptCount)
			}
		})
	}
}

func TestClaimPlatformPostForRetry(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)
	now := time.Now().UTC()
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)
	errMsg := "earlier failure"

	type claimCase struct {
		name string
		seed platformPostSeed
	}
	groups := []struct {
		name        string
		wantClaimed bool
		cases       []claimCase
	}{
		{
			name:        "claims a due row",
			wantClaimed: true,
			cases: []claimCase{
				{name: "failed row with retry time in the past", seed: platformPostSeed{Status: PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &past, ErrorMessage: &errMsg}},
			},
		},
		{
			name:        "refuses a row that is not claimable",
			wantClaimed: false,
			cases: []claimCase{
				{name: "retry time in the future", seed: platformPostSeed{Status: PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &future, ErrorMessage: &errMsg}},
				{name: "retry time is NULL", seed: platformPostSeed{Status: PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, ErrorMessage: &errMsg}},
				{name: "attempt_count equals max_attempts", seed: platformPostSeed{Status: PlatformPostStatusFailed, AttemptCount: 3, MaxAttempts: 3, NextRetryAt: &past, ErrorMessage: &errMsg}},
				{name: "status publishing", seed: platformPostSeed{Status: PlatformPostStatusPublishing, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &past}},
				{name: "status published", seed: platformPostSeed{Status: PlatformPostStatusPublished, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &past}},
			},
		},
	}

	for _, group := range groups {
		t.Run(group.name, func(t *testing.T) {
			t.Parallel()
			for _, tt := range group.cases {
				t.Run(tt.name, func(t *testing.T) {
					t.Parallel()
					ctx := context.Background()
					_, postID := createTestPost(t, s)
					before := seedPlatformPost(t, s, postID, tt.seed)

					got, claimed, err := s.ClaimPlatformPostForRetry(ctx, before.ID, now)

					require.NoError(t, err)
					require.Equal(t, group.wantClaimed, claimed)
					stored, err := s.GetPlatformPostByID(ctx, before.ID)
					require.NoError(t, err)
					if group.wantClaimed {
						assert.Equal(t, before.ID, got.ID)
						assert.Equal(t, PlatformPostStatusPublishing, got.Status)
						assert.Equal(t, PlatformPostStatusPublishing, stored.Status)
						assert.Equal(t, 1, stored.AttemptCount)
						assert.Nil(t, stored.ErrorMessage)
						assert.Nil(t, stored.NextRetryAt)
						return
					}
					assert.Equal(t, PlatformPost{}, got)
					assert.Equal(t, before, stored, "the row does not change")

					// Control: a due failed row is claimed by the same call.
					_, controlPostID := createTestPost(t, s)
					control := seedPlatformPost(t, s, controlPostID, platformPostSeed{Status: PlatformPostStatusFailed, AttemptCount: 1, MaxAttempts: 3, NextRetryAt: &past, ErrorMessage: &errMsg})
					controlGot, controlClaimed, controlErr := s.ClaimPlatformPostForRetry(ctx, control.ID, now)
					require.NoError(t, controlErr)
					require.True(t, controlClaimed, "a due row is claimed")
					assert.Equal(t, PlatformPostStatusPublishing, controlGot.Status)
				})
			}
		})
	}
}

func TestFailPlatformPost(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	t.Run("fails the row that the caller holds", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, postID := createTestPost(t, s)
		row := seedPlatformPost(t, s, postID, platformPostSeed{Status: PlatformPostStatusPublishing, AttemptCount: 1})
		retryAt := time.Now().Add(time.Minute).UTC()

		applied, err := s.FailPlatformPost(ctx, FailPlatformPostParams{
			ID: row.ID, From: PlatformPostStatusPublishing, AttemptCount: 1, ErrorMessage: "platform said no", NextRetryAt: &retryAt,
		})

		require.NoError(t, err)
		require.True(t, applied)
		stored, err := s.GetPlatformPostByID(ctx, row.ID)
		require.NoError(t, err)
		assert.Equal(t, PlatformPostStatusFailed, stored.Status)
		assert.Equal(t, 2, stored.AttemptCount)
		require.NotNil(t, stored.ErrorMessage)
		assert.Equal(t, "platform said no", *stored.ErrorMessage)
		require.NotNil(t, stored.NextRetryAt)
		assert.WithinDuration(t, retryAt, *stored.NextRetryAt, time.Second)
		assert.NotNil(t, stored.LastAttemptAt)
	})

	lateWriteTests := []struct {
		name string
		seed platformPostSeed
	}{
		{name: "row is now published", seed: platformPostSeed{Status: PlatformPostStatusPublished, AttemptCount: 1}},
		{name: "row is now awaiting_media", seed: platformPostSeed{Status: PlatformPostStatusAwaitingMedia, AttemptCount: 1}},
		{name: "row is in publishing again with attempt_count 2", seed: platformPostSeed{Status: PlatformPostStatusPublishing, AttemptCount: 2}},
	}
	t.Run("late write does not change a row that moved on", func(t *testing.T) {
		t.Parallel()
		for _, tt := range lateWriteTests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				_, postID := createTestPost(t, s)
				before := seedPlatformPost(t, s, postID, tt.seed)
				retryAt := time.Now().Add(time.Minute).UTC()

				applied, err := s.FailPlatformPost(ctx, FailPlatformPostParams{
					ID: before.ID, From: PlatformPostStatusPublishing, AttemptCount: 1, ErrorMessage: "late failure", NextRetryAt: &retryAt,
				})

				require.NoError(t, err)
				assert.False(t, applied)
				stored, err := s.GetPlatformPostByID(ctx, before.ID)
				require.NoError(t, err)
				assert.Equal(t, before, stored, "the row does not change")

				// Control: the same write applies to a row that the caller still holds.
				_, controlPostID := createTestPost(t, s)
				control := seedPlatformPost(t, s, controlPostID, platformPostSeed{Status: PlatformPostStatusPublishing, AttemptCount: 1})
				controlApplied, controlErr := s.FailPlatformPost(ctx, FailPlatformPostParams{
					ID: control.ID, From: PlatformPostStatusPublishing, AttemptCount: 1, ErrorMessage: "late failure", NextRetryAt: &retryAt,
				})
				require.NoError(t, controlErr)
				assert.True(t, controlApplied, "the held row is failed")
			})
		}
	})

	t.Run("age condition", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, postID := createTestPost(t, s)
		older := time.Now().Add(-16 * time.Minute).UTC()
		newer := time.Now().Add(-14 * time.Minute).UTC()
		olderRow := seedPlatformPost(t, s, postID, platformPostSeed{Status: PlatformPostStatusUploading, UpdatedAt: &older, Platform: PlatformX})
		newerRow := seedPlatformPost(t, s, postID, platformPostSeed{Status: PlatformPostStatusUploading, UpdatedAt: &newer, Platform: PlatformLinkedIn})
		cutoff := time.Now().Add(-15 * time.Minute).UTC()
		retryAt := time.Now().Add(time.Minute).UTC()

		olderApplied, err := s.FailPlatformPost(ctx, FailPlatformPostParams{
			ID: olderRow.ID, From: PlatformPostStatusUploading, AttemptCount: 0, ErrorMessage: "stuck", NextRetryAt: &retryAt, UpdatedBefore: &cutoff,
		})
		require.NoError(t, err)
		newerApplied, err := s.FailPlatformPost(ctx, FailPlatformPostParams{
			ID: newerRow.ID, From: PlatformPostStatusUploading, AttemptCount: 0, ErrorMessage: "stuck", NextRetryAt: &retryAt, UpdatedBefore: &cutoff,
		})
		require.NoError(t, err)

		assert.True(t, olderApplied)
		assert.False(t, newerApplied)
		storedOlder, err := s.GetPlatformPostByID(ctx, olderRow.ID)
		require.NoError(t, err)
		assert.Equal(t, PlatformPostStatusFailed, storedOlder.Status)
		require.NotNil(t, storedOlder.NextRetryAt)
		storedNewer, err := s.GetPlatformPostByID(ctx, newerRow.ID)
		require.NoError(t, err)
		assert.Equal(t, newerRow, storedNewer, "the newer row does not change")
	})
}

func TestUpdatePlatformPostStatus_PublishedAlwaysApplies(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name string
		from string
	}{
		{name: "from uploading", from: PlatformPostStatusUploading},
		{name: "from publishing", from: PlatformPostStatusPublishing},
		{name: "from failed", from: PlatformPostStatusFailed},
		{name: "from published", from: PlatformPostStatusPublished},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			_, postID := createTestPost(t, s)
			row := seedPlatformPost(t, s, postID, platformPostSeed{Status: tt.from, AttemptCount: 1})
			platformPostID := "x-" + uuid.New().String()[:8]
			now := time.Now().UTC()
			attempt := 2

			err := s.UpdatePlatformPostStatus(ctx, row.ID, PlatformPostStatusPublished, &platformPostID, &now, nil, &attempt, nil, &now)

			require.NoError(t, err)
			stored, err := s.GetPlatformPostByID(ctx, row.ID)
			require.NoError(t, err)
			assert.Equal(t, PlatformPostStatusPublished, stored.Status)
			require.NotNil(t, stored.PlatformPostID)
			assert.Equal(t, platformPostID, *stored.PlatformPostID)
			assert.Equal(t, 2, stored.AttemptCount)
		})
	}
}

func ownStalePlatformPosts(rows []StalePlatformPost, accountID uuid.UUID) []StalePlatformPost {
	own := make([]StalePlatformPost, 0)
	for _, row := range rows {
		if row.AccountID == accountID {
			own = append(own, row)
		}
	}
	return own
}

// TestTakeStalePlatformPosts shares one database with the other tests, so it is the only test that
// calls TakeStalePlatformPosts. Its subtests run one after the other.
func TestTakeStalePlatformPosts(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name        string
		status      string
		otherStatus string
	}{
		{name: "queued rows", status: PlatformPostStatusQueued, otherStatus: PlatformPostStatusMediaReady},
		{name: "media_ready rows", status: PlatformPostStatusMediaReady, otherStatus: PlatformPostStatusQueued},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			accountID, postID := createTestPost(t, s)
			now := time.Now().UTC()
			cutoff := now.Add(-10 * time.Minute)
			old := now.Add(-11 * time.Minute)
			recent := now.Add(-9 * time.Minute)

			setPostState(t, s, postID, PostStatusPublishing, now, false)
			oldRow := seedPlatformPost(t, s, postID, platformPostSeed{Status: tt.status, UpdatedAt: &old})
			recentRow := seedPlatformPost(t, s, postID, platformPostSeed{Status: tt.status, UpdatedAt: &recent})
			seedPlatformPost(t, s, postID, platformPostSeed{Status: tt.otherStatus, UpdatedAt: &old})
			deletedPostID := createExtraPost(t, s, accountID)
			seedPlatformPost(t, s, deletedPostID, platformPostSeed{Status: tt.status, UpdatedAt: &old})
			setPostState(t, s, deletedPostID, PostStatusPublishing, now, true)
			for _, parentStatus := range []string{PostStatusDraft, PostStatusScheduled} {
				notPublishingPostID := createExtraPost(t, s, accountID)
				setPostState(t, s, notPublishingPostID, parentStatus, now, false)
				seedPlatformPost(t, s, notPublishingPostID, platformPostSeed{Status: tt.status, UpdatedAt: &old})
			}

			// The test database clock can run behind the host clock, so allow a minute of drift.
			beforeTake := time.Now().UTC().Add(-time.Minute)
			first, err := s.TakeStalePlatformPosts(ctx, tt.status, cutoff, 1000)

			require.NoError(t, err)
			own := ownStalePlatformPosts(first, accountID)
			require.Len(t, own, 1, "only the old row of the state is taken")
			assert.Equal(t, oldRow.ID, own[0].ID)
			assert.Equal(t, postID, own[0].PostID)
			assert.Equal(t, accountID, own[0].AccountID)
			taken, err := s.GetPlatformPostByID(ctx, oldRow.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.status, taken.Status, "the status does not change")
			assert.False(t, taken.UpdatedAt.Before(beforeTake), "updated_at is new")
			untouched, err := s.GetPlatformPostByID(ctx, recentRow.ID)
			require.NoError(t, err)
			assert.Equal(t, recentRow.UpdatedAt, untouched.UpdatedAt, "a row that is not old keeps updated_at")

			second, err := s.TakeStalePlatformPosts(ctx, tt.status, cutoff, 1000)

			require.NoError(t, err)
			require.NotNil(t, second)
			assert.Empty(t, ownStalePlatformPosts(second, accountID))

			t.Run("skips a locked row and does not return it after the commit", func(t *testing.T) {
				lockedPostID := createExtraPost(t, s, accountID)
				setPostState(t, s, lockedPostID, PostStatusPublishing, now, false)
				lockedRow := seedPlatformPost(t, s, lockedPostID, platformPostSeed{Status: tt.status, UpdatedAt: &old})

				txCtx, tx, err := s.BeginTx(ctx)
				require.NoError(t, err)
				defer func() { _ = tx.Rollback() }()
				inTx, err := s.TakeStalePlatformPosts(txCtx, tt.status, cutoff, 1000)
				require.NoError(t, err)
				ownInTx := ownStalePlatformPosts(inTx, accountID)
				require.Len(t, ownInTx, 1)
				assert.Equal(t, lockedRow.ID, ownInTx[0].ID)

				timeoutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				whileLocked, err := s.TakeStalePlatformPosts(timeoutCtx, tt.status, cutoff, 1000)
				require.NoError(t, err)
				assert.Empty(t, ownStalePlatformPosts(whileLocked, accountID), "the locked row is skipped")

				require.NoError(t, tx.Commit())
				afterCommit, err := s.TakeStalePlatformPosts(ctx, tt.status, cutoff, 1000)
				require.NoError(t, err)
				assert.Empty(t, ownStalePlatformPosts(afterCommit, accountID), "the taken row does not come back")
			})

			t.Run("returns no more rows than the limit", func(t *testing.T) {
				// Rows far older than any other test row sort first, so the limit applies to them.
				veryOld := now.Add(-2 * time.Hour)
				for i := 0; i < 3; i++ {
					limitPostID := createExtraPost(t, s, accountID)
					setPostState(t, s, limitPostID, PostStatusPublishing, now, false)
					rowUpdatedAt := veryOld.Add(time.Duration(i) * time.Second)
					seedPlatformPost(t, s, limitPostID, platformPostSeed{Status: tt.status, UpdatedAt: &rowUpdatedAt})
				}

				firstTake, err := s.TakeStalePlatformPosts(ctx, tt.status, cutoff, 2)
				require.NoError(t, err)
				assert.Len(t, ownStalePlatformPosts(firstTake, accountID), 2)

				secondTake, err := s.TakeStalePlatformPosts(ctx, tt.status, cutoff, 2)
				require.NoError(t, err)
				assert.Len(t, ownStalePlatformPosts(secondTake, accountID), 1)
			})
		})
	}
}

func TestTakeStalePlatformPosts_RejectsStatus(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name   string
		status string
	}{
		{name: "rejects pending", status: PlatformPostStatusPending},
		{name: "rejects awaiting_media", status: PlatformPostStatusAwaitingMedia},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			_, postID := createTestPost(t, s)
			old := time.Now().UTC().Add(-11 * time.Minute)
			row := seedPlatformPost(t, s, postID, platformPostSeed{Status: tt.status, UpdatedAt: &old})

			got, err := s.TakeStalePlatformPosts(ctx, tt.status, time.Now().UTC().Add(-10*time.Minute), 1000)

			require.ErrorIs(t, err, ErrInvalidStaleStatus)
			assert.Nil(t, got)
			stored, err := s.GetPlatformPostByID(ctx, row.ID)
			require.NoError(t, err)
			assert.Equal(t, row.UpdatedAt, stored.UpdatedAt, "the row is not changed")
			assert.Equal(t, tt.status, stored.Status)
		})
	}
}

func TestUpdateAwaitingMediaHandle(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name        string
		status      string
		randomID    bool
		handles     []string
		wantUpdated bool
		wantHandle  string
	}{
		{
			name: "saves each new handle, keeps the handle on an empty one and keeps updated_at", status: PlatformPostStatusAwaitingMedia,
			handles: []string{`{"step":1}`, `{"step":2}`, `{"step":3}`, ""}, wantUpdated: true, wantHandle: `{"step":3}`,
		},
		{
			name: "returns false for a row in media_ready and keeps the handle", status: PlatformPostStatusMediaReady,
			handles: []string{`{"step":1}`}, wantUpdated: false, wantHandle: `{"step":0}`,
		},
		{
			name: "returns false for a random ID", status: PlatformPostStatusAwaitingMedia, randomID: true,
			handles: []string{`{"step":1}`}, wantUpdated: false, wantHandle: `{"step":0}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			_, postID := createTestPost(t, s)
			fourteenMinutesAgo := time.Now().UTC().Add(-14 * time.Minute)
			row := seedPlatformPost(t, s, postID, platformPostSeed{
				Status: tt.status, MediaHandle: `{"step":0}`, UpdatedAt: &fourteenMinutesAgo,
			})
			id := row.ID
			if tt.randomID {
				id = uuid.New()
			}

			for _, handle := range tt.handles {
				updated, err := s.UpdateAwaitingMediaHandle(ctx, id, json.RawMessage(handle))

				require.NoError(t, err)
				assert.Equal(t, tt.wantUpdated, updated)
			}

			stored, err := s.GetPlatformPostByID(ctx, row.ID)
			require.NoError(t, err)
			require.NotNil(t, stored.MediaHandle)
			assert.JSONEq(t, tt.wantHandle, string(*stored.MediaHandle))
			assert.Equal(t, row.UpdatedAt, stored.UpdatedAt, "updated_at does not change")
		})
	}
}

func TestGetStuckUploadingPlatformPosts(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	s := SetupTestStore(t)

	tests := []struct {
		name string
	}{
		{name: "returns only old uploading rows with a live parent"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			accountID, postID := createTestPost(t, s)
			older := time.Now().Add(-16 * time.Minute).UTC()
			newer := time.Now().Add(-14 * time.Minute).UTC()
			stuckRow := seedPlatformPost(t, s, postID, platformPostSeed{Status: PlatformPostStatusUploading, UpdatedAt: &older, Platform: PlatformX})
			seedPlatformPost(t, s, postID, platformPostSeed{Status: PlatformPostStatusUploading, UpdatedAt: &newer, Platform: PlatformLinkedIn})
			seedPlatformPost(t, s, postID, platformPostSeed{Status: PlatformPostStatusPublishing, UpdatedAt: &older, Platform: PlatformThreads})
			deletedPostID := createExtraPost(t, s, accountID)
			seedPlatformPost(t, s, deletedPostID, platformPostSeed{Status: PlatformPostStatusUploading, UpdatedAt: &older, Platform: PlatformX})
			_, err := s.GetDB().ExecContext(ctx, `UPDATE posts SET deleted_at = NOW() WHERE id = $1`, deletedPostID)
			require.NoError(t, err)

			got, err := s.GetStuckUploadingPlatformPosts(ctx, time.Now().Add(-15*time.Minute), 1000)

			require.NoError(t, err)
			require.NotNil(t, got)
			ownRows := make([]RetryablePlatformPost, 0)
			for _, row := range got {
				if row.AccountID == accountID {
					ownRows = append(ownRows, row)
				}
			}
			require.Len(t, ownRows, 1)
			assert.Equal(t, stuckRow.ID, ownRows[0].ID)
			assert.Equal(t, PlatformPostStatusUploading, ownRows[0].Status)
		})
	}
}

func TestStore_GetPlatformPostOwner(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}

	tests := []struct {
		name         string
		deleteParent bool
		unknownRowID bool
		wantErr      error
	}{
		{name: "returns the account, post and platform of a live post"},
		{name: "returns ErrNotFound when the parent post is deleted", deleteParent: true, wantErr: ErrNotFound},
		{name: "returns ErrNotFound when the platform post does not exist", unknownRowID: true, wantErr: ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := SetupTestStore(t)
			ctx := context.Background()
			accountID, postID := createTestPost(t, s)
			platformPost, err := s.CreatePlatformPost(ctx, CreatePlatformPostParams{PostID: postID, Platform: PlatformX})
			require.NoError(t, err)
			if tt.deleteParent {
				require.NoError(t, s.DeletePost(ctx, accountID, postID))
			}
			lookupID := platformPost.ID
			if tt.unknownRowID {
				lookupID = uuid.New()
			}

			owner, err := s.GetPlatformPostOwner(ctx, lookupID)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, PlatformPostOwner{AccountID: accountID, PostID: postID, Platform: PlatformX}, owner)
		})
	}
}
