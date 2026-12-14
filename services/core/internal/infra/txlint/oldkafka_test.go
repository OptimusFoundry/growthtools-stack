package txlint

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// forbiddenTexts are old topic names, the old constants and the old client import.
// Event types such as "post.publish" are not topic names and stay off this list.
var forbiddenTexts = []string{
	"TopicCaptureRequests",
	"TopicCaptureResults",
	"github.capture.requests",
	"github.capture.results",
	`"github.event"`,
	"EVENTS_CONSUMER_GROUP",
	"meerkat/services/core/internal/infra/clients/kafka",
}

const oldClientDir = "internal/infra/clients/kafka"

const selfFile = "internal/infra/txlint/oldkafka_test.go"

// finding is one forbidden text in one file.
type finding struct {
	File string
	Text string
}

// scanOldKafka walks the .go files under dir, skips the files in skip (paths
// relative to root), and returns one finding for each forbidden text in each file.
// It also reports a finding if the old client folder exists under root.
func scanOldKafka(root string, scanRoots []string, skip []string) ([]finding, error) {
	skipped := make(map[string]bool, len(skip))
	for _, s := range skip {
		skipped[filepath.ToSlash(s)] = true
	}

	findings := make([]finding, 0)
	if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(oldClientDir))); err == nil && info.IsDir() {
		findings = append(findings, finding{File: oldClientDir, Text: oldClientDir})
	}

	for _, scanRoot := range scanRoots {
		base := filepath.Join(root, scanRoot)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if errors.Is(walkErr, fs.ErrNotExist) && path == base {
					return nil
				}
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if skipped[rel] {
				return nil
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, text := range forbiddenTexts {
				if strings.Contains(string(body), text) {
					findings = append(findings, finding{File: rel, Text: text})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return findings, nil
}

func TestNoOldKafkaPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
	}{
		{name: "no source file holds an old topic name or the old client, and the client folder is gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			findings, err := scanOldKafka(coreRoot(t), scanRoots, []string{selfFile})
			require.NoError(t, err)
			assert.Empty(t, findings)
		})
	}
}

func TestNoOldKafkaPath_FlagsViolation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		files map[string]string
		want  []finding
	}{
		{
			name: "one finding for each bad file and none for the clean file",
			files: map[string]string{
				"internal/a.go":     "package a\n\nvar _ = TopicCaptureRequests\n",
				"internal/b.go":     "package b\n\nvar _ = TopicCaptureResults\n",
				"internal/c.go":     "package c\n\nconst t = \"github.capture.requests\"\n",
				"internal/d.go":     "package d\n\nconst t = \"github.capture.results\"\n",
				"internal/e.go":     "package e\n\nconst t = \"github.event\"\n",
				"internal/f.go":     "package f\n\nvar _ = \"EVENTS_CONSUMER_GROUP\"\n",
				"internal/g.go":     "package g\n\nimport _ \"meerkat/services/core/internal/infra/clients/kafka\"\n",
				"tests/h.go":        "package h\n\n// old name: TopicCaptureRequests\n",
				"internal/clean.go": "package clean\n\nconst eventType = \"post.publish\"\n",
			},
			want: []finding{
				{"internal/a.go", "TopicCaptureRequests"},
				{"internal/b.go", "TopicCaptureResults"},
				{"internal/c.go", "github.capture.requests"},
				{"internal/d.go", "github.capture.results"},
				{"internal/e.go", `"github.event"`},
				{"internal/f.go", "EVENTS_CONSUMER_GROUP"},
				{"internal/g.go", "meerkat/services/core/internal/infra/clients/kafka"},
				{"tests/h.go", "TopicCaptureRequests"},
			},
		},
		{
			name: "the old client folder is a finding",
			files: map[string]string{
				"internal/infra/clients/kafka/client.go": "package kafka\n",
			},
			want: []finding{{"internal/infra/clients/kafka", "internal/infra/clients/kafka"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for rel, body := range tt.files {
				path := filepath.Join(root, filepath.FromSlash(rel))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			}
			findings, err := scanOldKafka(root, scanRoots, nil)
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, findings)
		})
	}
}
