//go:build integration

package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// publishedPostFixture is a post that went from the publish call to published.
type publishedPostFixture struct {
	user testkit.SeedUser
	post store.Post
}

// publishPostThroughX seeds an account, an X connection with xToken and a draft
// post, calls publish, and waits until the platform post is published. The
// caller registers the X mock expectation for "Bearer "+xToken first.
func publishPostThroughX(t *testing.T, xToken string) publishedPostFixture {
	t.Helper()
	env := testenv.GlobalEnv
	ctx := context.Background()

	user := testkit.SeedUserWithAccount(t, env.DB, env.JWTSecret())
	testkit.SeedPlatformConnection(t, env.DB, user.AccountID, "x", xToken)
	post := testkit.SeedPost(t, env.DB, user.AccountID, testkit.PostOpts{})

	// env.AsUser signs the account ID as the user ID, which is not the ID of the seeded account.
	// The token of the seeded user carries the right account.
	requestBody, err := json.Marshal(map[string]any{"platforms": []string{"x"}})
	require.NoError(t, err)
	request, err := http.NewRequest(http.MethodPost, env.BaseURL+"/api/protected/posts/"+post.ID.String()+"/publish", bytes.NewReader(requestBody))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: "token", Value: user.Token})
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)

	testkit.WaitFor(t, func() bool {
		platformPosts, err := env.DB.GetPlatformPostsByPostID(ctx, post.ID)
		return err == nil && len(platformPosts) == 1 && platformPosts[0].Status == store.PlatformPostStatusPublished
	}, "platform post of "+post.ID.String()+" is published")

	return publishedPostFixture{user: user, post: post}
}

func TestPublishPipeline_postReachesPublished(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		wantStatus string
	}{
		{name: "post and platform post reach published through outbox and topics", wantStatus: store.PostStatusPublished},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := testenv.GlobalEnv
			xToken := "x-token-" + uuid.New().String()
			env.X.ExpectCreateTweet(t).
				ForAuth("Bearer "+xToken).
				ReturnJSON(http.StatusCreated, map[string]any{"data": map[string]any{"id": "tweet-" + uuid.New().String()[:8]}}).
				Times(1, t)
			publishedFixture := publishPostThroughX(t, xToken)

			testkit.WaitFor(t, func() bool {
				post, err := env.DB.GetPostByID(context.Background(), publishedFixture.user.AccountID, publishedFixture.post.ID)
				return err == nil && post.Status == tt.wantStatus
			}, "post "+publishedFixture.post.ID.String()+" is "+tt.wantStatus)

			post, err := env.DB.GetPostByID(context.Background(), publishedFixture.user.AccountID, publishedFixture.post.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.wantStatus, post.Status)

			platformPosts, err := env.DB.GetPlatformPostsByPostID(context.Background(), publishedFixture.post.ID)
			require.NoError(t, err)
			require.Len(t, platformPosts, 1)
			assert.Equal(t, store.PlatformPostStatusPublished, platformPosts[0].Status)
		})
	}
}
