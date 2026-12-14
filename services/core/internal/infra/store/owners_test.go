package store

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type ownersFile struct {
	Services []string          `yaml:"services"`
	Tables   map[string]string `yaml:"tables"`
}

func loadOwners(t *testing.T) ownersFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "database", "owners.yml"))
	require.NoError(t, err)
	var o ownersFile
	require.NoError(t, yaml.Unmarshal(raw, &o))
	return o
}

func TestOwners(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping store test in short mode")
	}
	t.Parallel()
	s := SetupTestStore(t)
	owners := loadOwners(t)

	var tables []string
	require.NoError(t, s.GetDB().Select(&tables, `
		SELECT c.relname FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p')
		  AND NOT c.relispartition AND c.relname <> 'flyway_schema_history'
		  AND c.relname NOT LIKE 'intx\_scratch\_%'`))
	inDB := make(map[string]bool, len(tables))
	for _, tbl := range tables {
		inDB[tbl] = true
	}

	tests := []struct {
		name string
		got  func() []string
	}{
		{"every table has an owner", func() []string {
			var missing []string
			for tbl := range inDB {
				if _, ok := owners.Tables[tbl]; !ok {
					missing = append(missing, tbl)
				}
			}
			return missing
		}},
		{"every owner row is a table", func() []string {
			var extra []string
			for tbl := range owners.Tables {
				if !inDB[tbl] {
					extra = append(extra, tbl)
				}
			}
			return extra
		}},
		{"owner is a listed service", func() []string {
			listed := make(map[string]bool, len(owners.Services))
			for _, svc := range owners.Services {
				listed[svc] = true
			}
			var bad []string
			for tbl, svc := range owners.Tables {
				if !listed[svc] {
					bad = append(bad, tbl+": "+svc)
				}
			}
			return bad
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.got()
			sort.Strings(got)
			assert.Empty(t, got)
		})
	}
}
