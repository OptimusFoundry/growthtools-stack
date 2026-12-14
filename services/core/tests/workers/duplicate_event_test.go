//go:build integration

package workers

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"meerkat/platform/kafka"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const postPublishDispatchGroup = "meerkat.post-publish.dispatch"

// pipelineGroups are the groups and topics that the publish flow passes through.
var pipelineGroups = []struct{ group, topic string }{
	{postPublishDispatchGroup, topics.PostPublish},
	{topics.PlatformPublishRequested + ".upload-media", topics.PlatformPublishRequested},
	{topics.PlatformPublishReady + ".finalize", topics.PlatformPublishReady},
}

func TestDuplicateEvent_sameEventIDAddsNoSecondPlatformPost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		wantEnvelopes int
		wantXCalls    int32
	}{
		{name: "the same outbox row sent twice gives two envelopes, one platform post and one X call", wantEnvelopes: 2, wantXCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := testenv.GlobalEnv
			brokers := env.Cfg.Kafka.Brokers
			brokerList := env.Cfg.Kafka.BrokerList()
			endsBeforePublish := testkit.KafkaEnds(t, brokers, topics.PostPublish)

			// AtLeast leaves the call count open, so a second call is counted and does not fall to the unmatched list.
			var xCalls atomic.Int32
			xToken := "x-token-" + uuid.New().String()
			env.X.ExpectCreateTweet(t).
				ForAuth("Bearer "+xToken).
				ReturnJSON(http.StatusCreated, map[string]any{"data": map[string]any{"id": "tweet-" + uuid.New().String()[:8]}}).
				AssertBodyJSON(func([]byte) error { xCalls.Add(1); return nil }).
				AtLeast(1, t)

			publishedFixture := publishPostThroughX(t, xToken)

			var publishRowID string
			for _, row := range env.OutboxRowsByKey(t, publishedFixture.post.ID.String()) {
				if row.Type == "post.publish" {
					publishRowID = row.ID.String()
					env.RepublishOutbox(t, row.ID)
					env.WaitPublished(t, row.ID)
				}
			}
			require.NotEmpty(t, publishRowID, "an outbox row of type post.publish exists")

			var envelopes []kafka.EventMessage
			testkit.WaitFor(t, func() bool {
				envelopes = testkit.KafkaFindAll(t, brokers, topics.PostPublish, endsBeforePublish,
					func(event kafka.EventMessage) bool { return event.ID == publishRowID })
				return len(envelopes) >= tt.wantEnvelopes
			}, "two envelopes of event "+publishRowID)
			assert.Len(t, envelopes, tt.wantEnvelopes)

			// The second delivery has to be consumed, and every downstream topic has to be idle, before the call count means anything.
			for _, pipelineGroup := range pipelineGroups {
				testkit.WaitFor(t, func() bool {
					lag, err := kafka.GroupLag(context.Background(), brokerList, pipelineGroup.group, pipelineGroup.topic)
					return err == nil && lag.Messages == 0
				}, "lag of "+pipelineGroup.group+" is 0")
			}

			platformPosts, err := env.DB.GetPlatformPostsByPostID(context.Background(), publishedFixture.post.ID)
			require.NoError(t, err)
			require.Len(t, platformPosts, 1)
			assert.Equal(t, store.PlatformPostStatusPublished, platformPosts[0].Status)
			assert.Equal(t, tt.wantXCalls, xCalls.Load(), "the X mock got one create-tweet call for the token of this test")
		})
	}
}
