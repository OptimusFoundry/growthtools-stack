package events

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap/zapcore"

	"meerkat/platform/observability"
)

func TestEmitter_Line(t *testing.T) {
	t.Parallel()

	accountID, userID, projectID, runID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	spanCtx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8}, TraceFlags: trace.FlagsSampled,
	}))
	boolDef := Def{Name: "test_bool", Set: "product", Fields: []Field{{"flag", KindBool}}}

	tests := []struct {
		name  string
		ctx   context.Context
		emit  func(e *Emitter, ctx context.Context)
		check func(t *testing.T, recorded []Recorded, raw map[string]any)
	}{
		{
			name: "sign_in carries ids and fields",
			ctx:  context.Background(),
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, SignIn, IDs{AccountID: accountID, UserID: userID}, String("method", "google"))
			},
			check: func(t *testing.T, recorded []Recorded, raw map[string]any) {
				require.Len(t, recorded, 1)
				assert.Equal(t, Recorded{
					Name:   "sign_in",
					IDs:    IDs{AccountID: accountID, UserID: userID},
					Fields: map[string]any{"method": "google"},
				}, recorded[0])
				assert.Equal(t, "test", raw["service"])
				assert.NotContains(t, raw, "trace_id")
				assert.NotContains(t, raw, "project_id")
				ts, ok := raw["ts"].(string)
				require.True(t, ok)
				parsed, err := time.Parse(tsLayout, ts)
				require.NoError(t, err)
				assert.Equal(t, time.UTC, parsed.Location())
				assert.True(t, strings.HasSuffix(ts, "Z"))
			},
		},
		{
			name: "trace id from a valid span context",
			ctx:  spanCtx,
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, SignIn, IDs{AccountID: accountID}, String("method", "magic_link"))
			},
			check: func(t *testing.T, _ []Recorded, raw map[string]any) {
				assert.Equal(t, traceID.String(), raw["trace_id"])
			},
		},
		{
			name: "turn_ended encodes every kind",
			ctx:  context.Background(),
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, TurnEnded, IDs{AccountID: accountID, ProjectID: projectID},
					ID("run_id", runID), String("provider", "provider-a"), String("model", "m"),
					Int("input_tokens", 10), Int("output_tokens", 5), String("status", "ok"))
			},
			check: func(t *testing.T, recorded []Recorded, _ map[string]any) {
				require.Len(t, recorded, 1)
				assert.Equal(t, projectID, recorded[0].IDs.ProjectID)
				assert.Equal(t, runID, recorded[0].Fields["run_id"])
				assert.Equal(t, int64(10), recorded[0].Fields["input_tokens"])
				assert.Equal(t, int64(5), recorded[0].Fields["output_tokens"])
				assert.Equal(t, "provider-a", recorded[0].Fields["provider"])
			},
		},
		{
			name: "credits_spent carries spend",
			ctx:  context.Background(),
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, CreditsSpent, IDs{AccountID: accountID, ProjectID: projectID},
					String("kind", "model"), String("provider", "provider-a"), String("model", "m"),
					Int("micro_credits", 1500))
			},
			check: func(t *testing.T, recorded []Recorded, _ map[string]any) {
				require.Len(t, recorded, 1)
				assert.Equal(t, int64(1500), recorded[0].Fields["micro_credits"])
				assert.Equal(t, "model", recorded[0].Fields["kind"])
				assert.Equal(t, "m", recorded[0].Fields["model"])
			},
		},
		{
			name: "float field decodes as float64",
			ctx:  context.Background(),
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, RunEnded, IDs{AccountID: accountID, ProjectID: projectID},
					ID("run_id", runID), Float("duration_seconds", 1.5))
			},
			check: func(t *testing.T, recorded []Recorded, _ map[string]any) {
				require.Len(t, recorded, 1)
				assert.Equal(t, float64(1.5), recorded[0].Fields["duration_seconds"])
			},
		},
		{
			name: "nil id value is left out",
			ctx:  context.Background(),
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, RunStarted, IDs{AccountID: accountID, ProjectID: projectID},
					ID("run_id", uuid.Nil), String("origin", "chat"))
			},
			check: func(t *testing.T, recorded []Recorded, _ map[string]any) {
				require.Len(t, recorded, 1)
				assert.NotContains(t, recorded[0].Fields, "run_id")
				assert.Contains(t, recorded[0].Fields, "origin")
			},
		},
		{
			name: "bool field",
			ctx:  context.Background(),
			emit: func(e *Emitter, ctx context.Context) {
				e.Emit(ctx, boolDef, IDs{AccountID: accountID}, Bool("flag", true))
			},
			check: func(t *testing.T, recorded []Recorded, _ map[string]any) {
				require.Len(t, recorded, 1)
				assert.Equal(t, true, recorded[0].Fields["flag"])
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			emitter, recorder := NewTest(testDefs)
			tt.emit(emitter, tt.ctx)

			bodies := recorder.bodies()
			require.Len(t, bodies, 1)
			var raw map[string]any
			require.NoError(t, json.Unmarshal([]byte(bodies[0]), &raw))
			tt.check(t, recorder.Events(t), raw)
		})
	}
}

func TestEmitter_StringCut(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  int
	}{
		{"cuts 100 ASCII characters to 64", strings.Repeat("a", 100), 64},
		{"cuts 70 multibyte runes to 64 valid runes", strings.Repeat("é", 70), 64},
		{"leaves exactly 64 characters unchanged", strings.Repeat("b", 64), 64},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			emitter, recorder := NewTest(testDefs)
			emitter.Emit(context.Background(), SignIn, IDs{AccountID: uuid.New()}, String("method", tt.input))

			recorded := recorder.Events(t)
			require.Len(t, recorded, 1)
			method, ok := recorded[0].Fields["method"].(string)
			require.True(t, ok)
			assert.True(t, utf8.ValidString(method))
			assert.Equal(t, tt.want, utf8.RuneCountInString(method))
		})
	}
}

func TestEmitter_ViolationsPanicOnTestEmitter(t *testing.T) {
	t.Parallel()

	accountID := uuid.New()
	tests := []struct {
		name string
		emit func(e *Emitter)
		want string
	}{
		{
			"nil account",
			func(e *Emitter) { e.Emit(context.Background(), SignIn, IDs{}) },
			"events: dropped sign_in: account_id is nil",
		},
		{
			"user id on an event without one",
			func(e *Emitter) {
				e.Emit(context.Background(), RunStarted, IDs{AccountID: accountID, UserID: uuid.New()})
			},
			"events: dropped run_started: user_id is not an id of this event",
		},
		{
			"project id on an event without one",
			func(e *Emitter) {
				e.Emit(context.Background(), SignIn, IDs{AccountID: accountID, ProjectID: uuid.New()})
			},
			"events: dropped sign_in: project_id is not an id of this event",
		},
		{
			"unknown field",
			func(e *Emitter) {
				e.Emit(context.Background(), SignIn, IDs{AccountID: accountID}, String("colour", "x"))
			},
			`events: dropped sign_in: field "colour" is not a field of this event`,
		},
		{
			"wrong kind",
			func(e *Emitter) { e.Emit(context.Background(), SignIn, IDs{AccountID: accountID}, Int("method", 1)) },
			`events: dropped sign_in: field "method" is Int, want String`,
		},
		{
			"duplicate field",
			func(e *Emitter) {
				e.Emit(context.Background(), SignIn, IDs{AccountID: accountID}, String("method", "a"), String("method", "b"))
			},
			`events: dropped sign_in: field "method" is given twice`,
		},
		{
			"NaN float",
			func(e *Emitter) {
				e.Emit(context.Background(), StorageMetered, IDs{AccountID: accountID}, Float("seconds", math.NaN()))
			},
			`events: dropped storage_metered: field "seconds" is not a finite number`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+" panics", func(t *testing.T) {
			t.Parallel()

			emitter, _ := NewTest(testDefs)
			assert.PanicsWithValue(t, tt.want, func() { tt.emit(emitter) })
		})
	}
}

func TestEmitter_ProductionWarnsOncePerEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		defs      []Def
		wantWarns int
	}{
		{"two bad emits of one event warn once", []Def{SignIn, SignIn}, 1},
		{"bad emits of two events warn twice", []Def{SignIn, SignUp}, 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			emitter, recorder := newTestEmitter(false, testDefs)
			var buf bytes.Buffer
			emitter.SetLogger(observability.NewLoggerTo(&buf, zapcore.WarnLevel))

			for _, d := range tt.defs {
				emitter.Emit(context.Background(), d, IDs{})
			}

			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			assert.Len(t, lines, tt.wantWarns)
			assert.Empty(t, recorder.bodies())
		})
	}
}

func TestEmitter_NilIsNoop(t *testing.T) {
	t.Parallel()

	noEndpoint, shutdown, err := New(observability.Config{ServiceName: "meerkat-test"})
	require.NoError(t, err)
	require.NotNil(t, shutdown)

	tests := []struct {
		name    string
		emitter *Emitter
	}{
		{"nil emitter", nil},
		{"emitter from New with no endpoint", noEndpoint},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.NotPanics(t, func() {
				tt.emitter.Emit(context.Background(), SignIn, IDs{}, String("method", "google"))
				tt.emitter.SetLogger(nil)
			})
		})
	}
}
