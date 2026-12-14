package buildinfo

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// GitSHA is a package-level var, so these cases mutate shared state and must not run in parallel with each other.
func TestVersion(t *testing.T) {
	tests := []struct {
		name string
		sha  string
		want string
	}{
		{name: "a link-time git sha is returned as the version", sha: "abc1234", want: "abc1234"},
		{name: "an unset sha falls back to dev when there is no vcs revision", sha: "", want: "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prev := GitSHA
			t.Cleanup(func() { GitSHA = prev })
			GitSHA = tt.sha

			assert.Equal(t, tt.want, Version())
		})
	}
}
