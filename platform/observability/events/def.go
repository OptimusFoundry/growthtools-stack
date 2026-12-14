package events

type Kind int

const (
	KindString Kind = iota
	KindInt
	KindFloat
	KindBool
	KindID
)

func (k Kind) String() string {
	switch k {
	case KindString:
		return "String"
	case KindInt:
		return "Int"
	case KindFloat:
		return "Float"
	case KindBool:
		return "Bool"
	case KindID:
		return "ID"
	}
	return "Unknown"
}

type Field struct {
	Name string
	Kind Kind
}

// IDs lists the optional ids (user_id, project_id) the event may carry; account_id is always required.
type Def struct {
	Name, Set, Question string
	IDs                 []string
	Fields              []Field
}
