package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePartitions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{name: "parses a valid positive integer", raw: "12", want: 12},
		{name: "rejects zero", raw: "0", wantErr: true},
		{name: "rejects a negative number", raw: "-4", wantErr: true},
		{name: "rejects a non-numeric value", raw: "twelve", wantErr: true},
		{name: "rejects an empty string", raw: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parsePartitions(tt.raw)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "KAFKA_PARTITIONS")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
