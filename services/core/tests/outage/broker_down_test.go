//go:build integration

package outage

import (
	"net/http"
	"testing"

	"meerkat/platform/kafka"
	"meerkat/platform/outbox"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// publishWhileBrokerIsDown starts a publisher over a switch, sets the switch
// down, seeds an account and a draft post, and calls publish. It returns once
// the outbox row of the post has failed at least one send.
func publishWhileBrokerIsDown(t *testing.T, env *testenv.Env) (switchedPublisherFixture, store.Post, outbox.Row) {
	t.Helper()
	publisherFixture := startSwitchedPublisher(t, env)
	publisherFixture.brokerSwitch.Down()

	user := testkit.SeedUserWithAccount(t, env.DB, env.JWTSecret())
	post := testkit.SeedPost(t, env.DB, user.AccountID, testkit.PostOpts{})

	require.Equal(t, http.StatusOK, publishPostToX(t, env.BaseURL, user, post))

	var failedRow outbox.Row
	testkit.WaitFor(t, func() bool {
		rows := env.OutboxRowsByKey(t, post.ID.String())
		if len(rows) != 1 || rows[0].Attempts <= 0 {
			return false
		}
		failedRow = rows[0]
		return true
	}, "outbox row of post "+post.ID.String()+" has a failed attempt")
	return publisherFixture, post, failedRow
}

func TestBrokerDown_publishSucceedsAndRowStays(t *testing.T) {
	tests := []struct {
		name string
	}{
		{name: "publish returns 200 and the row stays unpublished with an error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testenv.GlobalEnv
			_, post, failedRow := publishWhileBrokerIsDown(t, env)

			assert.Greater(t, failedRow.Attempts, 0)
			assert.Nil(t, failedRow.PublishedAt)
			require.NotNil(t, failedRow.LastError)
			assert.Contains(t, *failedRow.LastError, errBrokerDown.Error())
			assert.Equal(t, topics.PostPublish, failedRow.Topic)
			assert.Equal(t, post.ID.String(), failedRow.Key)
		})
	}
}

func TestBrokerDown_rowIsSentAfterBrokerReturns(t *testing.T) {
	tests := []struct {
		name string
	}{
		{name: "the row is published and one envelope with its ID reaches the topic"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testenv.GlobalEnv
			brokers := env.Cfg.Kafka.BrokerList()
			joinedBrokers := env.Cfg.Kafka.Brokers

			publisherFixture, post, failedRow := publishWhileBrokerIsDown(t, env)
			require.Nil(t, failedRow.PublishedAt)

			endsBefore := testkit.KafkaEnds(t, joinedBrokers, topics.PostPublish)
			require.NotEmpty(t, brokers)

			publisherFixture.brokerSwitch.Up()
			publisherFixture.publisher.Nudge()

			publishedRow := env.WaitPublished(t, failedRow.ID)
			require.NotNil(t, publishedRow.PublishedAt)

			envelopes := testkit.KafkaFindAll(t, joinedBrokers, topics.PostPublish, endsBefore, func(event kafka.EventMessage) bool {
				return event.ID == failedRow.ID.String()
			})
			require.Len(t, envelopes, 1)
			assert.Equal(t, post.ID.String(), envelopes[0].Data["post_id"])
		})
	}
}
