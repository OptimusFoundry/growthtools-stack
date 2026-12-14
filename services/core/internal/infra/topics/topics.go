// Package topics holds the Kafka topic names and specs of the core service.
package topics

import "meerkat/platform/kafka"

const (
	PostPublish              = "meerkat.post-publish"
	PlatformPublishRequested = "meerkat.platform-publish-requested"
	PlatformPublishReady     = "meerkat.platform-publish-ready"
	GitHubCaptureRequests    = "meerkat.github-capture-requests"
	GitHubCaptureResults     = "meerkat.github-capture-results"
	GitHubDraftGenerate      = "meerkat.github-draft-generate"
	GitHubBlogGenerate       = "meerkat.github-blog-generate"
	ShowcaseDraftGenerate    = "meerkat.showcase-draft-generate"
	AnalyticsCollect         = "meerkat.analytics-collect"
)

const Partitions = 3

// All returns the nine topic names in table order.
func All() []string {
	return []string{
		PostPublish, PlatformPublishRequested, PlatformPublishReady,
		GitHubCaptureRequests, GitHubCaptureResults, GitHubDraftGenerate,
		GitHubBlogGenerate, ShowcaseDraftGenerate, AnalyticsCollect,
	}
}

// Specs returns one spec for each topic name.
func Specs() []kafka.TopicSpec {
	names := All()
	specs := make([]kafka.TopicSpec, 0, len(names))
	for _, name := range names {
		specs = append(specs, kafka.TopicSpec{Name: name, Partitions: Partitions})
	}
	return specs
}
