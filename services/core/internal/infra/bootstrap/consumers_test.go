package bootstrap

import (
	"context"
	"reflect"
	"testing"

	"meerkat/platform/observability"
	platformmetrics "meerkat/platform/observability/metrics"
	platformworkers "meerkat/platform/workers"
	coremetrics "meerkat/services/core/internal/infra/observability/metrics"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newConsumerProcessorsFixture builds the 8 processors with no dependencies; the table only reads them.
func newConsumerProcessorsFixture() consumerProcessors {
	logger := observability.NewLogger()
	return consumerProcessors{
		dispatch:      workers.NewDispatchWorker(nil, nil, logger),
		mediaUpload:   workers.NewMediaUploadWorker(nil, nil, nil, nil, logger),
		finalizer:     workers.NewFinalizerWorker(nil, nil, nil, logger),
		captureResult: workers.NewCaptureResultWorker(nil, nil, logger),
		draft:         workers.NewDraftGeneratorWorker(nil, logger),
		blog:          workers.NewBlogGeneratorWorker(nil, logger),
		showcaseDraft: workers.NewShowcaseDraftGeneratorWorker(nil, logger),
		analytics:     workers.NewAnalyticsWorker(nil, nil, nil, logger),
	}
}

func TestConsumerTable_Entries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		wantEntries []struct{ topic, purpose, group string }
	}{
		{
			name: "has 8 entries whose group is topic.purpose, one worker each",
			wantEntries: []struct{ topic, purpose, group string }{
				{topics.PostPublish, "dispatch", "meerkat.post-publish.dispatch"},
				{topics.PlatformPublishRequested, "upload-media", "meerkat.platform-publish-requested.upload-media"},
				{topics.PlatformPublishReady, "finalize", "meerkat.platform-publish-ready.finalize"},
				{topics.GitHubCaptureResults, "apply-capture-result", "meerkat.github-capture-results.apply-capture-result"},
				{topics.GitHubDraftGenerate, "generate-draft", "meerkat.github-draft-generate.generate-draft"},
				{topics.GitHubBlogGenerate, "generate-blog", "meerkat.github-blog-generate.generate-blog"},
				{topics.ShowcaseDraftGenerate, "generate-showcase-draft", "meerkat.showcase-draft-generate.generate-showcase-draft"},
				{topics.AnalyticsCollect, "collect-analytics", "meerkat.analytics-collect.collect-analytics"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			processorsFixture := newConsumerProcessorsFixture()
			wantProcessors := []platformworkers.EventProcessor{
				processorsFixture.dispatch,
				processorsFixture.mediaUpload,
				processorsFixture.finalizer,
				processorsFixture.captureResult,
				processorsFixture.draft,
				processorsFixture.blog,
				processorsFixture.showcaseDraft,
				processorsFixture.analytics,
			}
			specs := consumerTable(processorsFixture)

			require.Len(t, specs, len(tt.wantEntries))
			require.Len(t, wantProcessors, len(tt.wantEntries))
			seenGroups := make(map[string]struct{}, len(specs))
			for i, spec := range specs {
				want := tt.wantEntries[i]
				group := groupFor(spec.Topic, spec.Purpose)
				assert.Same(t, wantProcessors[i], spec.Processor, "worker of %s", group)
				assert.Equal(t, want.topic, spec.Topic)
				assert.Equal(t, want.purpose, spec.Purpose)
				assert.Equal(t, want.group, group)
				assert.Equal(t, spec.Topic+"."+spec.Purpose, group)
				assert.Equal(t, 1, spec.Workers, "workers of %s", group)
				assert.NotNil(t, spec.Processor, "processor of %s", group)
				seenGroups[group] = struct{}{}
			}
			assert.Len(t, seenGroups, len(specs), "groups are unique")
		})
	}
}

func TestConsumerTable_NoCaptureRequestsConsumer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		forbidden   string
		wantEntries int
	}{
		{name: "core does not consume the capture requests topic", forbidden: topics.GitHubCaptureRequests, wantEntries: 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			specs := consumerTable(newConsumerProcessorsFixture())

			require.Len(t, specs, tt.wantEntries)
			for _, spec := range specs {
				assert.NotEqual(t, tt.forbidden, spec.Topic)
			}
		})
	}
}

func TestConsumerTable_CaptureResultHook(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		hookedTopic string
		wantEntries int
	}{
		{name: "only the capture results entry has an OnExhausted hook", hookedTopic: topics.GitHubCaptureResults, wantEntries: 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			processorsFixture := newConsumerProcessorsFixture()
			specs := consumerTable(processorsFixture)
			wantHook := reflect.ValueOf(processorsFixture.captureResult.OnExhausted).Pointer()

			require.Len(t, specs, tt.wantEntries)
			hooked := 0
			for _, spec := range specs {
				if spec.Topic == tt.hookedTopic {
					require.NotNil(t, spec.OnExhausted, "hook of %s", spec.Topic)
					assert.Equal(t, wantHook, reflect.ValueOf(spec.OnExhausted).Pointer(), "hook of %s is the capture-result OnExhausted", spec.Topic)
					assert.Same(t, processorsFixture.captureResult, spec.Processor)
					hooked++
					continue
				}
				assert.Nil(t, spec.OnExhausted, "hook of %s", spec.Topic)
			}
			assert.Equal(t, 1, hooked)
		})
	}
}

func TestWireConsumers_OneConsumerPerSpec(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		brokers []string
	}{
		{name: "builds one consumer named after the group of each spec", brokers: []string{"localhost:9092"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			specs := consumerTable(newConsumerProcessorsFixture())
			require.Len(t, specs, 8)
			registry, _ := platformmetrics.NewTest()

			wired := wireConsumers(tt.brokers, specs, registry, observability.NewLogger())

			require.Len(t, wired, len(specs))
			for i, spec := range specs {
				assert.Equal(t, groupFor(spec.Topic, spec.Purpose), wired[i].Name)
				assert.NotNil(t, wired[i].Consumer)
			}
		})
	}
}

func TestBackgroundWorkers_Names(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		wantNames []string
	}{
		{
			name: "registers the 6 timer workers with the purge worker and no consumer",
			wantNames: []string{
				"scheduler-worker",
				"ready-reconciler",
				"recovery-worker",
				"analytics-producer-worker",
				"retry-worker",
				"outbox-purge-worker",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			logger := observability.NewLogger()
			storeFixture := &store.Store{}

			background := backgroundWorkers(storeFixture, outbox.NewWriter(storeFixture, logger), &clients{}, &procs{}, logger)

			gotNames := make([]string, 0, len(background))
			for _, w := range background {
				gotNames = append(gotNames, w.Name())
			}
			require.Len(t, gotNames, len(tt.wantNames))
			assert.ElementsMatch(t, tt.wantNames, gotNames)
		})
	}
}

func TestBuildRegistry_RetryMetric(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		group string
	}{
		{name: "builds a registry that accepts the exhausted retries counter with a group label", group: "meerkat.post-publish.dispatch"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			registry, shutdown, err := buildRegistry(observability.Config{ServiceName: "core-test"}, observability.NewLogger())

			require.NoError(t, err)
			require.NotNil(t, registry)
			require.NotNil(t, shutdown)
			t.Cleanup(func() { _ = shutdown(context.Background()) })
			assert.NotPanics(t, func() {
				registry.Add(coremetrics.ConsumerRetriesExhausted, 1, coremetrics.Group(tt.group))
			})
			assert.Contains(t, coremetrics.Catalogue(), coremetrics.ConsumerRetriesExhausted)
		})
	}
}
