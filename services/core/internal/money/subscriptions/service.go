package subscriptions

import (
	"meerkat/services/core/internal/infra/observability"
	"meerkat/services/core/internal/infra/store"
)

type SubscriptionService struct {
	logger    *observability.Logger
	stripeKey string
	store     store.Store
}

func New(logger *observability.Logger, stripeKey string, store store.Store) SubscriptionService {
	return SubscriptionService{
		logger:    logger,
		stripeKey: stripeKey,
		store:     store,
	}
}
