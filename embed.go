// Package pescoop embeds the VERSION file so dev builds report the
// real version; release builds override via -ldflags.
package pescoop

import _ "embed"

//go:embed VERSION
var VersionFile string
