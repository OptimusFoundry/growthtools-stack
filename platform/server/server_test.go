package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestListenAddr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		port int
		want string
	}{
		{name: "port 8080 binds all interfaces", port: 8080, want: ":8080"},
		{name: "port 9090 binds all interfaces", port: 9090, want: ":9090"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := New(tt.port, nil)

			assert.Equal(t, tt.want, s.Addr())
		})
	}
}
