package metrics

import "github.com/google/uuid"

type Label struct{ key, val string }

func (l Label) Key() string   { return l.key }
func (l Label) Value() string { return l.val }

func NewLabel(key, val string) Label { return Label{key: key, val: val} }

func IDLabel(key string, id uuid.UUID) Label {
	if id == uuid.Nil {
		return Label{key: key}
	}
	return Label{key: key, val: id.String()}
}
