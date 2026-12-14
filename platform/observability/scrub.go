package observability

import (
	"errors"
	"fmt"
	"strings"

	"github.com/getsentry/sentry-go"
)

const maxScrubMessageRunes = 200

// sqlStater matches *pgconn.PgError without importing pgconn.
type sqlStater interface {
	SQLState() string
}

type statusCoder interface {
	StatusCode() int
}

// ScrubEvent strips everything that can carry user text. Tags and Fingerprint
// are kept: they hold only identifiers.
func ScrubEvent(e *sentry.Event, h *sentry.EventHint) *sentry.Event {
	if e == nil {
		return nil
	}

	var hinted error
	if h != nil {
		if err, ok := h.OriginalException.(error); ok {
			hinted = err
		}
	}
	for i := range e.Exception {
		ex := &e.Exception[i]
		switch {
		case hinted != nil:
			ex.Value = ErrorChain(hinted)
		case isChainForm(ex.Type, ex.Value):
		default:
			ex.Value = ex.Type
		}
	}

	e.Request = nil
	e.User = sentry.User{}
	e.Breadcrumbs = nil
	e.Modules = nil

	kept := make(map[string]sentry.Context, 2)
	for _, k := range []string{"os", "runtime"} {
		if c, ok := e.Contexts[k]; ok {
			kept[k] = c
		}
	}
	e.Contexts = kept

	if r := []rune(e.Message); len(r) > maxScrubMessageRunes {
		e.Message = string(r[:maxScrubMessageRunes])
	}
	return e
}

func isChainForm(typ, value string) bool {
	return typ != "" && (value == typ ||
		strings.HasPrefix(value, typ+" > ") ||
		strings.HasPrefix(value, typ+" ("))
}

// ErrorChain renders only the Go types along the unwrap path, never the
// messages, so user text cannot leak through an error string.
func ErrorChain(err error) string {
	if err == nil {
		return ""
	}
	var parts []string
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		part := fmt.Sprintf("%T", cur)
		if ss, ok := cur.(sqlStater); ok && ss.SQLState() != "" {
			part += " (" + ss.SQLState() + ")"
		} else if sc, ok := cur.(statusCoder); ok {
			part += fmt.Sprintf(" (%d)", sc.StatusCode())
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " > ")
}
