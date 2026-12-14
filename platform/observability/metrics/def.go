package metrics

type Kind int

const (
	Counter Kind = iota
	FloatCounter
	Histogram
	Gauge
)

type Def struct {
	Name     string
	Kind     Kind
	Unit     string
	Question string
	Labels   []string
}
