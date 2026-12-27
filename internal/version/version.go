package version

import "strings"

// Version, Commit, and BuildTime are overridden at build time via -ldflags "-X ...".
var (
	Version   = "dev"
	Commit    = "unknown"
	BuildTime = ""
)

// NormalizedVersion returns the trimmed build version, defaulting to "dev".
func NormalizedVersion() string {
	v := strings.TrimSpace(Version)
	if v == "" {
		return "dev"
	}
	return v
}
