package kafka

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"meerkat/platform/observability"

	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func headerKeys(headers []kafka.Header) []string {
	keys := make([]string, 0, len(headers))
	for _, h := range headers {
		keys = append(keys, h.Key)
	}
	return keys
}

func TestNewMessage(t *testing.T) {
	t.Parallel()

	event := EventMessage{
		ID:        "evt-1",
		Type:      "user.created",
		AccountID: "acct-1",
		Data:      map[string]interface{}{"k": "v"},
	}

	tests := []struct {
		name     string
		withSpan bool
		wantKeys []string
	}{
		{
			name:     "carries event_type, account_id, traceparent and trace_id when ctx has a span",
			withSpan: true,
			wantKeys: []string{"event_type", "account_id", HeaderTraceparent, HeaderTraceID},
		},
		{
			name:     "carries exactly event_type and account_id when ctx has no span",
			withSpan: false,
			wantKeys: []string{"event_type", "account_id"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			if tt.withSpan {
				var span trace.Span
				ctx, span = observability.StartSpan(ctx, "producer")
				defer span.End()
			}

			msg, err := newMessage(ctx, event)
			require.NoError(t, err)

			assert.ElementsMatch(t, tt.wantKeys, headerKeys(msg.Headers))
			assert.Equal(t, []string{"user.created"}, headerValues(msg.Headers, "event_type"))
			assert.Equal(t, []string{"acct-1"}, headerValues(msg.Headers, "account_id"))
			assert.Equal(t, "acct-1", string(msg.Key))
			assert.NotEmpty(t, msg.Value)

			if tt.withSpan {
				traceID := observability.TraceIDFromContext(ctx)
				require.Regexp(t, `^[0-9a-f]{32}$`, traceID)
				assert.Equal(t, []string{traceID}, headerValues(msg.Headers, HeaderTraceID))
			}
		})
	}
}

func TestEventMessage_JSON(t *testing.T) {
	t.Parallel()

	event := EventMessage{ID: "evt-1", Type: "user.created", AccountID: "acct-1", Partition: 3, Offset: 42}
	hidden := []string{"partition", "offset", "Partition", "Offset"}

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "marshal leaves out partition and offset",
			run: func(t *testing.T) {
				raw, err := json.Marshal(event)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(raw, &decoded))
				keys := make([]string, 0, len(decoded))
				for k := range decoded {
					keys = append(keys, k)
				}
				assert.ElementsMatch(t, []string{"id", "type", "account_id", "data", "timestamp"}, keys)
				for _, k := range hidden {
					assert.NotContains(t, decoded, k)
				}
				assert.Equal(t, "evt-1", decoded["id"])
				assert.Equal(t, "user.created", decoded["type"])
			},
		},
		{
			name: "kafka message value leaves out partition and offset",
			run: func(t *testing.T) {
				msg, err := newMessage(context.Background(), event)
				require.NoError(t, err)
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(msg.Value, &decoded))
				for _, k := range hidden {
					assert.NotContains(t, decoded, k)
				}
				assert.Equal(t, "evt-1", decoded["id"])
				assert.Equal(t, "user.created", decoded["type"])
			},
		},
		{
			name: "decode leaves partition and offset zero",
			run: func(t *testing.T) {
				payload := `{"id":"evt-1","type":"x","partition":3,"offset":42,"Partition":3,"Offset":42}`
				var got EventMessage
				require.NoError(t, json.Unmarshal([]byte(payload), &got))
				assert.Equal(t, "evt-1", got.ID)
				assert.Equal(t, 0, got.Partition)
				assert.Equal(t, int64(0), got.Offset)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
}

// buildMessages is the seam B7 adds to producer.go as a Producer method:
// func (p *Producer) buildMessages(ctx context.Context, events []EventMessage) []kafka.Message
func TestProducerBuildMessages(t *testing.T) {
	t.Parallel()

	good := func(id string) EventMessage {
		return EventMessage{ID: id, Type: "user.created", AccountID: "acct-1", Data: map[string]interface{}{"k": "v"}}
	}
	// A channel in Data makes json.Marshal fail.
	bad := EventMessage{ID: "bad", Type: "user.created", AccountID: "acct-1", Data: map[string]interface{}{"c": make(chan int)}}

	tests := []struct {
		name     string
		events   []EventMessage
		wantKeys []string
	}{
		{
			name:     "returns a message per event when all marshal",
			events:   []EventMessage{good("a"), good("b")},
			wantKeys: []string{"acct-1", "acct-1"},
		},
		{
			name:     "skips the unmarshalable event and returns only the good messages",
			events:   []EventMessage{good("a"), bad, good("b")},
			wantKeys: []string{"acct-1", "acct-1"},
		},
		{
			name:     "returns no messages when every event is unmarshalable",
			events:   []EventMessage{bad},
			wantKeys: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := &Producer{logger: observability.NewLogger()}

			msgs := p.buildMessages(context.Background(), tt.events)

			require.Len(t, msgs, len(tt.wantKeys))
			for _, m := range msgs {
				assert.NotEmpty(t, m.Value)
				assert.NotEmpty(t, m.Key)
				assert.Equal(t, []string{"user.created"}, headerValues(m.Headers, "event_type"))
			}
		})
	}
}

func TestNewProducer_WriterConfig(t *testing.T) {
	t.Parallel()

	partitions := []int{0, 1, 2, 3, 4, 5}
	keys := [][]byte{[]byte("run-a"), []byte("run-b"), []byte("run-c")}
	base := ProducerConfig{Brokers: []string{"localhost:9092"}, Topic: "t"}
	with := func(mutate func(*ProducerConfig)) ProducerConfig {
		cfg := base
		mutate(&cfg)
		return cfg
	}

	tests := []struct {
		name           string
		cfg            ProducerConfig
		wantAsync      bool
		wantAcks       kafka.RequiredAcks
		wantHash       bool
		wantBatchTO    time.Duration
		wantBatchBytes int64
	}{
		{
			name:      "zero-value profile is async with the LeastBytes balancer",
			cfg:       base,
			wantAsync: true,
			wantAcks:  kafka.RequireNone,
		},
		{
			name:      "ProfileAsync is async with the LeastBytes balancer",
			cfg:       with(func(c *ProducerConfig) { c.Profile = ProfileAsync }),
			wantAsync: true,
			wantAcks:  kafka.RequireNone,
		},
		{
			name:        "ProfileDurable is sync with RequireAll acks, hash balancer and 10ms batch timeout",
			cfg:         with(func(c *ProducerConfig) { c.Profile = ProfileDurable }),
			wantAcks:    kafka.RequireAll,
			wantHash:    true,
			wantBatchTO: 10 * time.Millisecond,
		},
		{
			name:        "ProfileKeyed stays async but uses the hash balancer and 10ms batch timeout",
			cfg:         with(func(c *ProducerConfig) { c.Profile = ProfileKeyed }),
			wantAsync:   true,
			wantAcks:    kafka.RequireNone,
			wantHash:    true,
			wantBatchTO: 10 * time.Millisecond,
		},
		{
			name: "BatchBytes sets the writer batch size cap on the durable profile",
			cfg: with(func(c *ProducerConfig) {
				c.Profile = ProfileDurable
				c.BatchBytes = 2048
			}),
			wantAcks:       kafka.RequireAll,
			wantHash:       true,
			wantBatchTO:    10 * time.Millisecond,
			wantBatchBytes: 2048,
		},
		{
			name:           "BatchBytes sets the writer batch size cap on the async profile",
			cfg:            with(func(c *ProducerConfig) { c.BatchBytes = 4096 }),
			wantAsync:      true,
			wantAcks:       kafka.RequireNone,
			wantBatchBytes: 4096,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := NewProducer(tt.cfg, observability.NewLogger())
			require.NotNil(t, p.writer)

			assert.Equal(t, tt.wantAsync, p.writer.Async)
			assert.Equal(t, tt.wantAcks, p.writer.RequiredAcks)
			assert.Equal(t, tt.wantBatchTO, p.writer.BatchTimeout)
			assert.Equal(t, tt.wantBatchBytes, p.writer.BatchBytes)

			_, isHash := p.writer.Balancer.(*kafka.Hash)
			assert.Equal(t, tt.wantHash, isHash)
			if !tt.wantHash {
				assert.IsType(t, &kafka.LeastBytes{}, p.writer.Balancer)
				return
			}
			for _, key := range keys {
				first := p.writer.Balancer.Balance(kafka.Message{Key: key}, partitions...)
				for i := 0; i < 20; i++ {
					assert.Equal(t, first, p.writer.Balancer.Balance(kafka.Message{Key: key}, partitions...))
				}
			}
		})
	}
}
