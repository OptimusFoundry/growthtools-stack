package products

import (
	"meerkat/services/core/internal/infra/observability"
	"meerkat/services/core/internal/infra/store"

	"github.com/stripe/stripe-go/v85"
)

type ProductService struct {
	logger    *observability.Logger
	stripeKey string
	store     store.Store
}

func New(stripeKey string, store store.Store, logger *observability.Logger) ProductService {
	stripe.Key = stripeKey
	return ProductService{
		logger:    logger,
		stripeKey: stripeKey,
		store:     store,
	}
}
