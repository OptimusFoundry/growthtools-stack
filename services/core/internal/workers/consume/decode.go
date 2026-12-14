package consume

import (
	"encoding/json"
	"fmt"

	"meerkat/platform/kafka"
)

// DecodeData decodes event.Data into T. Every failure wraps ErrMalformed.
func DecodeData[T any](event kafka.EventMessage) (T, error) {
	var zero T
	if len(event.Data) == 0 {
		return zero, fmt.Errorf("%w: empty data", ErrMalformed)
	}
	raw, err := json.Marshal(event.Data)
	if err != nil {
		return zero, fmt.Errorf("%w: marshal data: %v", ErrMalformed, err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, fmt.Errorf("%w: unmarshal data: %v", ErrMalformed, err)
	}
	if v, ok := any(out).(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return zero, fmt.Errorf("%w: %v", ErrMalformed, err)
		}
	}
	return out, nil
}
