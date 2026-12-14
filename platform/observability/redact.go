package observability

import (
	"encoding/json"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

const unredactable = "[unredactable]"

var redactedKeys = map[string]struct{}{
	"text":          {},
	"prompt":        {},
	"body":          {},
	"reply":         {},
	"content":       {},
	"tool_input":    {},
	"password":      {},
	"secret":        {},
	"token":         {},
	"access_token":  {},
	"refresh_token": {},
	"api_key":       {},
	"authorization": {},
	"cookie":        {},
}

func isRedactedKey(key string) bool {
	_, ok := redactedKeys[strings.ToLower(key)]
	return ok
}

// redactedField returns false when the field must be dropped entirely.
func redactedField(key string, value interface{}) (zapcore.Field, bool) {
	if isRedactedKey(key) {
		return zapcore.Field{}, false
	}
	switch v := value.(type) {
	case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64,
		float32, float64, time.Time, time.Duration:
		return zap.Any(key, value), true
	case error:
		return zap.NamedError(key, v), true
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return zap.String(key, unredactable), true
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return zap.String(key, unredactable), true
	}
	return zap.Any(key, stripRedacted(decoded)), true
}

func stripRedacted(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if isRedactedKey(k) {
				delete(t, k)
				continue
			}
			t[k] = stripRedacted(val)
		}
		return t
	case []any:
		for i, val := range t {
			t[i] = stripRedacted(val)
		}
		return t
	default:
		return v
	}
}
