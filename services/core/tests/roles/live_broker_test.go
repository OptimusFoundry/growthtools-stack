//go:build integration

package roles

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"meerkat/platform/kafka"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	groupPrefix = "meerkat."
	// groupDrainBound covers the 30 s that a group keeps the member of a killed process.
	groupDrainBound = 45 * time.Second
	apiWindow       = 15 * time.Second
)

// contractGroups are the 8 consumer groups that the role workers joins.
var contractGroups = []string{
	"meerkat.post-publish.dispatch",
	"meerkat.platform-publish-requested.upload-media",
	"meerkat.platform-publish-ready.finalize",
	"meerkat.github-capture-results.apply-capture-result",
	"meerkat.github-draft-generate.generate-draft",
	"meerkat.github-blog-generate.generate-blog",
	"meerkat.showcase-draft-generate.generate-showcase-draft",
	"meerkat.analytics-collect.collect-analytics",
}

// outboxRowFixture is the one unsent outbox row that both cases use.
type outboxRowFixture struct {
	rowID           uuid.UUID
	key             string
	endsBeforeWrite map[int]int64
}

func newOutboxRowFixture(t *testing.T, env *testenv.Env) outboxRowFixture {
	t.Helper()
	brokers := env.Cfg.Kafka.Brokers
	require.NoError(t, kafka.EnsureTopics(context.Background(), env.Cfg.Kafka.BrokerList(), topics.Specs()))
	endsBeforeWrite := testkit.KafkaEnds(t, brokers, topics.PostPublish)

	user := testkit.SeedUserWithAccount(t, env.DB, env.JWTSecret())
	postID := uuid.New()

	// A span would not do here, because an earlier server.Run ends the tracing of the process.
	ctx, err := observability.ContextWithTraceID(context.Background(), strings.ReplaceAll(uuid.New().String(), "-", ""))
	require.NoError(t, err)
	row, err := env.DB.InsertOutbox(ctx, store.InsertOutboxParams{
		AccountID: user.AccountID,
		Topic:     topics.PostPublish,
		Key:       postID.String(),
		Type:      "post.publish",
		Payload:   store.JSONB{"post_id": postID.String(), "account_id": user.AccountID.String(), "platforms": []any{"x"}},
		Headers:   store.JSONB{},
	})
	require.NoError(t, err)
	return outboxRowFixture{rowID: row.ID, key: postID.String(), endsBeforeWrite: endsBeforeWrite}
}

func waitForNoGroupMembers(t *testing.T, brokers string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), groupDrainBound)
	defer cancel()
	var lastErr error
	var lastMembers map[string]int
	pollErr := testkit.Poll(ctx, 500*time.Millisecond, func() bool {
		lastMembers, lastErr = testkit.KafkaGroupMembers(ctx, brokers, groupPrefix)
		return lastErr == nil && len(lastMembers) == 0
	})
	require.NoError(t, pollErr, "groups still have members: %v, last error: %v", lastMembers, lastErr)
}

func TestRun_LiveBroker(t *testing.T) {
	env := testenv.GlobalEnv
	if testing.Short() {
		t.Skip("needs the live broker of the test stack")
	}
	brokers := env.Cfg.Kafka.Brokers
	rowFixture := newOutboxRowFixture(t, env)

	// The cases run in this order and never in parallel. The second case proves
	// that the row that the first case left alone can be sent.
	tests := []struct {
		name       string
		deployable config.Deployable
		verify     func(t *testing.T, role *roleProcess)
	}{
		{
			name:       "api leaves the outbox row unsent and joins no group",
			deployable: config.DeployAPI,
			verify: func(t *testing.T, role *roleProcess) {
				rowIsUntouched := func() bool {
					rows := env.OutboxRowsByKey(t, rowFixture.key)
					return len(rows) == 1 && rows[0].PublishedAt == nil && rows[0].ClaimedAt == nil && rows[0].ClaimedBy == nil
				}
				windowCtx, cancel := context.WithTimeout(context.Background(), apiWindow)
				defer cancel()
				violationErr := testkit.Poll(windowCtx, 200*time.Millisecond, func() bool {
					if !rowIsUntouched() {
						return true
					}
					members, err := testkit.KafkaGroupMembers(context.Background(), brokers, groupPrefix)
					return err == nil && len(members) > 0
				})
				require.ErrorIs(t, violationErr, context.DeadlineExceeded, "api touched the row or joined a group")

				members, err := testkit.KafkaGroupMembers(context.Background(), brokers, groupPrefix)
				require.NoError(t, err)
				assert.Empty(t, members)
				assert.True(t, rowIsUntouched(), "the row is unsent and unclaimed")
				assert.Equal(t, http.StatusOK, role.statusOf("/health"))
			},
		},
		{
			name:       "workers sends the same row and joins the 8 groups",
			deployable: config.DeployWorkers,
			verify: func(t *testing.T, role *roleProcess) {
				publishedRow := env.WaitPublished(t, rowFixture.rowID)
				assert.NotNil(t, publishedRow.PublishedAt)

				var members map[string]int
				testkit.WaitFor(t, func() bool {
					var err error
					members, err = testkit.KafkaGroupMembers(context.Background(), brokers, groupPrefix)
					return err == nil && len(members) >= len(contractGroups)
				}, "each of the 8 groups has a member")
				joinedGroups := make([]string, 0, len(members))
				for group := range members {
					joinedGroups = append(joinedGroups, group)
				}
				assert.ElementsMatch(t, contractGroups, joinedGroups)

				messages := testkit.KafkaFindAll(t, brokers, topics.PostPublish, rowFixture.endsBeforeWrite,
					func(event kafka.EventMessage) bool { return event.ID == rowFixture.rowID.String() })
				assert.Len(t, messages, 1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			waitForNoGroupMembers(t, brokers)
			role := startRole(t, brokers, tt.deployable)
			tt.verify(t, role)
			role.stop(t)
		})
	}
}
