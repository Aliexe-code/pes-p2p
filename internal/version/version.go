// Package version reports the build version.
package version

import (
	"strings"

	pescoop "pescoop"
)

// Version is set by GoReleaser via -ldflags; empty in dev builds.
var Version string

func Current() string {
	if Version != "" {
		return strings.TrimPrefix(Version, "v")
	}
	return strings.TrimSpace(pescoop.VersionFile)
}
