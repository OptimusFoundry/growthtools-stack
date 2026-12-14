//go:generate go run go.uber.org/mock/mockgen@latest -source=publisher.go -destination=mocks/mock_publisher.go -package=mocks

package kafka

import "context"

type Publisher interface {
	PublishEvent(ctx context.Context, e EventMessage) error
}

var _ Publisher = (*Producer)(nil)
