package bootstrap

import (
	"meerkat/platform/observability"
	"meerkat/services/core/internal/infra/config"
	"meerkat/services/core/internal/infra/store"
	"meerkat/services/core/internal/outbox"
	"meerkat/services/core/internal/workers"
)

// buildWorkers constructs the workers.Manager and registers all background
// workers. The Manager is stored on deps.WorkerManager. Consumers are not
// workers: Dependencies.Components starts them after the topics exist.
func buildWorkers(cfg *config.Config, logger *observability.Logger, deps *Dependencies, s *store.Store, cl *clients, p *procs) {
	deps.WorkerManager = workers.NewManager(logger)
	for _, w := range backgroundWorkers(s, outbox.NewWriter(s, logger), cl, p, logger) {
		deps.WorkerManager.Register(w)
	}
}

// backgroundWorkers lists the workers that run on a timer: the scheduler,
// the ready reconciler, the recovery worker, the analytics producer, the
// retry worker and the outbox purge worker. It lists no consumer.
func backgroundWorkers(s *store.Store, writer *outbox.Writer, cl *clients, p *procs, logger *observability.Logger) []workers.Worker {
	retryWorker := workers.NewRetryWorker(s, cl.adapterRegistry, &p.platforms, logger)
	if cl.urlSigner != nil {
		retryWorker.SetURLSigner(cl.urlSigner)
	}

	return []workers.Worker{
		workers.NewSchedulerWorker(s, writer, logger),
		workers.NewReadyReconciler(s, writer, cl.adapterRegistry, &p.platforms, logger),
		workers.NewRecoveryWorker(s, writer, logger),
		workers.NewAnalyticsProducerWorker(s, writer, logger),
		retryWorker,
		outbox.NewPurgeWorker(s, logger),
	}
}
