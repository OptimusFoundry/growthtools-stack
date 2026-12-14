// Package bootstrap starts and stops a service process and its components.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"meerkat/platform/observability"
)

type Component struct {
	Name      string
	Start     func(context.Context) error
	Stop      func()
	SyncStart bool
	Last      bool
}

func NoErr(f func(context.Context)) func(context.Context) error {
	return func(ctx context.Context) error {
		f(ctx)
		return nil
	}
}

func StartAll(ctx context.Context, logger *observability.Logger, cs []Component) error {
	for _, c := range cs {
		if c.SyncStart {
			if err := c.Start(ctx); err != nil {
				return fmt.Errorf("failed to start %s: %w", c.Name, err)
			}
			continue
		}
		go func() {
			if err := c.Start(ctx); err != nil && !errors.Is(err, context.Canceled) {
				logger.Error(ctx, c.Name+" stopped with error", err)
			}
		}()
	}
	return nil
}

func StopOrder(cs []Component) (parallel, after []Component) {
	parallel = make([]Component, 0)
	after = make([]Component, 0)
	for _, c := range cs {
		if c.Last {
			after = append(after, c)
			continue
		}
		parallel = append(parallel, c)
	}
	return parallel, after
}

func StopAll(cs []Component) {
	parallel, after := StopOrder(cs)
	var wg sync.WaitGroup
	for _, c := range parallel {
		wg.Add(1)
		go func(fn func()) {
			defer wg.Done()
			fn()
		}(c.Stop)
	}
	wg.Wait()
	for _, c := range after {
		c.Stop()
	}
}

func WaitForSignal() {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
}
