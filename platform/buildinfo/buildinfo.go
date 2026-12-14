// Package buildinfo reports the running build's version from the link-time GitSHA or the VCS revision.
package buildinfo

import "runtime/debug"

// GitSHA is set at link time via -ldflags -X.
var GitSHA string

func Version() string {
	if GitSHA != "" {
		return GitSHA
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && s.Value != "" {
				return s.Value
			}
		}
	}
	return "dev"
}
