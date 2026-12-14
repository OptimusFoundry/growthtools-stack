package config

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabase_ReadOnlyConnectionString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		db           Database
		wantHost     string
		wantPassword string
	}{
		{
			name:         "a hostname joins the port",
			db:           Database{Username: "u", Password: "p", Host: "db.local", Port: "5432", Name: "app"},
			wantHost:     "db.local:5432",
			wantPassword: "p",
		},
		{
			name:         "an IPv6 host is bracketed",
			db:           Database{Username: "u", Password: "p", Host: "::1", Port: "5432", Name: "app"},
			wantHost:     "[::1]:5432",
			wantPassword: "p",
		},
		{
			name:         "reserved characters in the password do not alter the url",
			db:           Database{Username: "u", Password: "p@ss/w:rd", Host: "db.local", Port: "5432", Name: "app"},
			wantHost:     "db.local:5432",
			wantPassword: "p@ss/w:rd",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.db.ReadOnlyConnectionString()

			u, err := url.Parse(got)
			require.NoError(t, err)
			assert.Equal(t, tt.wantHost, u.Host)
			assert.Equal(t, "/app", u.Path)
			assert.Equal(t, "on", u.Query().Get("default_transaction_read_only"))
			assert.Equal(t, "u", u.User.Username())
			pw, _ := u.User.Password()
			assert.Equal(t, tt.wantPassword, pw)
		})
	}
}
