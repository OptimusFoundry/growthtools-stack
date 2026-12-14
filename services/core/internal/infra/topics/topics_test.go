package topics

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTopics_All(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "holds nine unique meerkat names with plain specs"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			constants := []string{
				PostPublish, PlatformPublishRequested, PlatformPublishReady,
				GitHubCaptureRequests, GitHubCaptureResults, GitHubDraftGenerate,
				GitHubBlogGenerate, ShowcaseDraftGenerate, AnalyticsCollect,
			}

			all := All()
			require.Len(t, all, 9)
			assert.Equal(t, constants, all)

			seen := map[string]bool{}
			for _, name := range all {
				assert.True(t, strings.HasPrefix(name, "meerkat."), "name %q lacks the meerkat. prefix", name)
				assert.False(t, seen[name], "name %q is duplicated", name)
				seen[name] = true
			}
			for _, name := range constants {
				assert.Contains(t, all, name)
			}

			specs := Specs()
			require.Len(t, specs, len(all))
			for i, spec := range specs {
				assert.Equal(t, all[i], spec.Name)
				assert.Equal(t, 3, spec.Partitions)
				assert.Zero(t, spec.Retention)
				assert.Zero(t, spec.MaxMessageBytes)
			}
			assert.Equal(t, 3, Partitions)
		})
	}
}
