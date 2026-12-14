//go:build integration

package workers

import (
	"context"
	"testing"

	"meerkat/platform/kafka"
	platformmetrics "meerkat/platform/observability/metrics"
	"meerkat/services/core/internal/workers/consume"
	"meerkat/services/core/tests/testenv"
	"meerkat/services/core/tests/testkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

type decodedPayload struct {
	Name string `json:"name"`
}

func TestConsumerMalformed_badJSONAndEmptyDataSkipped(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "bad JSON is dropped, empty data is skipped with no retry, and the good event is processed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := testenv.GlobalEnv
			brokers := env.Cfg.Kafka.Brokers
			registry, metricsKit := platformmetrics.NewTest()

			var processor *recordingProcessor
			processor = newRecordingProcessor(func(_ context.Context, event kafka.EventMessage, _ int) error {
				if _, err := consume.DecodeData[decodedPayload](event); err != nil {
					return err
				}
				processor.recordWork(event.ID)
				return nil
			})
			topicFixture := startRetryConsumer(t, processor, registry)

			partitionKey := uuid.New().String()
			emptyDataEventID := "empty-" + uuid.New().String()
			goodEventID := "good-" + uuid.New().String()

			testkit.ProduceRaw(t, brokers, topicFixture.topic, partitionKey, []byte("this is not json"))
			produceEvent(t, topicFixture.topic, emptyDataEventID, partitionKey, map[string]interface{}{})
			produceEvent(t, topicFixture.topic, goodEventID, partitionKey, map[string]interface{}{"name": "ok"})

			testkit.WaitFor(t, func() bool { return processor.workOf(goodEventID) >= 1 }, "good event "+goodEventID+" is processed")
			waitForLagZero(t, topicFixture)

			assert.Equal(t, 1, processor.callsOf(emptyDataEventID), "empty data is not retried")
			assert.Equal(t, 0, processor.workOf(emptyDataEventID), "empty data does no work")
			assert.Equal(t, 1, processor.callsOf(goodEventID))
			assert.Equal(t, 1, processor.workOf(goodEventID))
			assert.Equal(t, 0, processor.callsOf(""), "bad JSON never reaches the processor")
			assert.Empty(t, exhaustedPoints(metricsKit.Collect(t)))
		})
	}
}
