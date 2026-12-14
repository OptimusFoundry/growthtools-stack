package processor

import (
	"context"
	"meerkat/services/core/internal/money/products"
)

func (p *BillingProcessor) ListPrices(ctx context.Context) ([]products.Price, error) {
	return p.productService.ListPrices(ctx)
}
