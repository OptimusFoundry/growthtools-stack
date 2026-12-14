package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKafkaConfig_BrokerList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		brokers string
		want    []string
	}{
		{name: "trims spaces around each item", brokers: "a:9092, b:9092", want: []string{"a:9092", "b:9092"}},
		{name: "drops empty items", brokers: "a:9092,,", want: []string{"a:9092"}},
		{name: "keeps the single default broker", brokers: "localhost:9092", want: []string{"localhost:9092"}},
		{name: "returns an empty slice for an empty string", brokers: "", want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := KafkaConfig{Brokers: tt.brokers}.BrokerList()
			assert.NotNil(t, got)
			assert.Equal(t, tt.want, got)
		})
	}
}
