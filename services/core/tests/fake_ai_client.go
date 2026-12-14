//go:build integration

package tests

import (
	"context"
	"strings"
	"sync"
	"time"

	"meerkat/services/core/internal/infra/clients/aiclient"
)

// fakeAIClient is a shared test double for every internal/ai/* package.
// Each AI package only uses a subset of aiclient.Client methods; implementing
// all four here means one fakeAIClient can stand in for classifier, describer,
// planner, socialposts.Generator, and blog.Generator.
type fakeAIClient struct {
	CreateMessageFn     func(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error)
	CreateJSONMessageFn func(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int) (string, error)
	StreamMessageFn     func(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int, onChunk func(string)) error
	StreamJSONMessageFn func(ctx context.Context, systemPrompt string, messages []aiclient.Message, maxTokens int, onChunk func(string)) error

	// barrier, when set, makes each AI method wait for the other parties
	// before it answers, so that concurrent deliveries reach the save step together.
	barrier *aiBarrier
}

// aiBarrier opens when parties calls have arrived, or when timeout ends, and
// stays open after that.
type aiBarrier struct {
	parties int
	timeout time.Duration

	mu      sync.Mutex
	arrived int
	open    chan struct{}
}

// newAIBarrier makes a barrier for parties calls that opens after timeout at the latest.
func newAIBarrier(parties int, timeout time.Duration) *aiBarrier {
	return &aiBarrier{parties: parties, timeout: timeout, open: make(chan struct{})}
}

// Arrive waits until the barrier opens.
func (b *aiBarrier) Arrive() {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.parties {
		close(b.open)
	}
	b.mu.Unlock()

	timer := time.NewTimer(b.timeout)
	defer timer.Stop()
	select {
	case <-b.open:
	case <-timer.C:
	}
}

// Arrivals returns how many calls have arrived at the barrier.
func (b *aiBarrier) Arrivals() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.arrived
}

func (f *fakeAIClient) CreateMessage(ctx context.Context, sys string, msgs []aiclient.Message, max int) (string, error) {
	if f.barrier != nil {
		f.barrier.Arrive()
	}
	if f.CreateMessageFn != nil {
		return f.CreateMessageFn(ctx, sys, msgs, max)
	}
	return "", nil
}

func (f *fakeAIClient) CreateJSONMessage(ctx context.Context, sys string, msgs []aiclient.Message, max int) (string, error) {
	if f.barrier != nil {
		f.barrier.Arrive()
	}
	if f.CreateJSONMessageFn != nil {
		return f.CreateJSONMessageFn(ctx, sys, msgs, max)
	}
	return "", nil
}

func (f *fakeAIClient) StreamMessage(ctx context.Context, sys string, msgs []aiclient.Message, max int, onChunk func(string)) error {
	if f.barrier != nil {
		f.barrier.Arrive()
	}
	if f.StreamMessageFn != nil {
		return f.StreamMessageFn(ctx, sys, msgs, max, onChunk)
	}
	return nil
}

func (f *fakeAIClient) StreamJSONMessage(ctx context.Context, sys string, msgs []aiclient.Message, max int, onChunk func(string)) error {
	if f.barrier != nil {
		f.barrier.Arrive()
	}
	if f.StreamJSONMessageFn != nil {
		return f.StreamJSONMessageFn(ctx, sys, msgs, max, onChunk)
	}
	return nil
}

// newFakeAIClient creates a preconfigured fake that dispatches on system prompt keywords.
// It returns appropriate canned responses for classifier, describer, planner, and generator calls.
func newFakeAIClient() *fakeAIClient {
	return &fakeAIClient{
		CreateMessageFn: func(ctx context.Context, sys string, msgs []aiclient.Message, max int) (string, error) {
			// Dispatch by inspecting the system prompt. Order matters — check the
			// most-specific marker first. The planner prompt contains the word
			// "descriptions" which naively matches "describe" too, so the planner
			// branch has to win before any describer check.

			// commitclassifier
			if strings.Contains(sys, "release-notes editor") {
				return `{"worthwhile": true, "reason": "demo feature"}`, nil
			}

			// mediaplanner — before describer (see note above)
			if strings.Contains(sys, "editorial director") {
				return `{"keep_indexes": [1, 2], "mode": "thread", "thread_parts": 2, "reason": "demo"}`, nil
			}

			// mediadescriber — describer prompts start with "Describe this"
			if strings.Contains(sys, "Describe this") {
				return "A clean demo of the feature in action showing the UI.", nil
			}

			// socialposts generator — any remaining call is post generation
			return `Generated post content for the feature.`, nil
		},
		CreateJSONMessageFn: func(ctx context.Context, sys string, msgs []aiclient.Message, max int) (string, error) {
			// Same dispatch logic as CreateMessageFn, but for JSON-specific methods.
			// For this test, socialposts may call CreateJSONMessage if it needs structured output.

			if strings.Contains(sys, "release-notes editor") {
				return `{"worthwhile": true, "reason": "demo feature"}`, nil
			}

			if strings.Contains(sys, "editorial director") {
				return `{"keep_indexes": [1, 2], "mode": "thread", "thread_parts": 2, "reason": "demo"}`, nil
			}

			// Default
			return `{}`, nil
		},
	}
}
