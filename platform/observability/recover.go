package observability

import (
	"context"
	"fmt"
)

// PanicError carries the panic value's type only: its text may hold user data.
type PanicError struct {
	Where string
	Type  string
}

func (p PanicError) Error() string {
	return "panic in " + p.Where + " (" + p.Type + ")"
}

// Recover must be deferred directly (`defer l.Recover(ctx, ...)`) for recover()
// to take effect. It never re-panics.
func (l *Logger) Recover(ctx context.Context, where string) {
	if r := recover(); r != nil {
		l.Error(ctx, where+" panicked", PanicError{Where: where, Type: fmt.Sprintf("%T", r)})
	}
}
