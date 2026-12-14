//go:build integration

package testenv

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	platformbootstrap "meerkat/platform/bootstrap"
	"meerkat/services/core/internal/infra/topics"
	"meerkat/services/core/tests/testkit"

	segmentio "github.com/segmentio/kafka-go"
)

// logBuffer is a writer with a mutex, so that the logger and a reader can use it together.
type logBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// workerState holds the runtime that StartWorkers starts once for each process.
type workerState struct {
	once       sync.Once
	err        error
	cancel     context.CancelFunc
	components []platformbootstrap.Component
}

// StartWorkers starts Deps.Components() once for each process, on one cancel
// context, and returns nil when every topic of topics.All() exists. A second
// call starts nothing and returns the result of the first call.
func (e *Env) StartWorkers() error {
	e.workers.once.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		e.workers.cancel = cancel
		e.workers.components = e.Deps.Components()

		if err := platformbootstrap.StartAll(ctx, e.logger, e.workers.components); err != nil {
			e.workers.err = err
			return
		}

		brokers := e.Cfg.Kafka.BrokerList()
		var missing []string
		waitCtx, waitCancel := context.WithTimeout(ctx, testkit.AsyncWait)
		defer waitCancel()
		pollErr := testkit.Poll(waitCtx, 100*time.Millisecond, func() bool {
			missing = missingTopics(waitCtx, brokers)
			return len(missing) == 0
		})
		if pollErr != nil {
			e.workers.err = fmt.Errorf("testenv: topics do not exist: %s: %w", strings.Join(missing, ", "), pollErr)
		}
	})
	return e.workers.err
}

// missingTopics returns the topics of topics.All() that the broker does not list with a partition.
func missingTopics(ctx context.Context, brokers []string) []string {
	all := topics.All()
	client := &segmentio.Client{Addr: segmentio.TCP(brokers...), Timeout: 5 * time.Second}
	meta, err := client.Metadata(ctx, &segmentio.MetadataRequest{Topics: all})
	if err != nil {
		return all
	}
	present := make(map[string]bool, len(meta.Topics))
	for _, topic := range meta.Topics {
		present[topic.Name] = topic.Error == nil && len(topic.Partitions) > 0
	}
	missing := make([]string, 0)
	for _, name := range all {
		if !present[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

// stopWorkers cancels the worker context and stops the components in parallel.
func (e *Env) stopWorkers() {
	if e.workers.cancel == nil {
		return
	}
	e.workers.cancel()
	platformbootstrap.StopAll(e.workers.components)
}

// Logs returns the log text of the run.
func (e *Env) Logs() string {
	return e.logs.String()
}

// JWTSecret returns the secret that signs the test tokens.
func (e *Env) JWTSecret() string {
	return e.jwtSecret
}
