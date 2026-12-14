// Package buildinfo holds the version of this build. Release builds set the
// values with -ldflags "-X github.com/TylerConlee/TicketPulse/buildinfo.Version=1.2.0 ...".
package buildinfo

import (
	"runtime/debug"
	"strings"
)

var (
	// Version is the release version without a leading "v", or "dev".
	Version = "dev"
	// Commit is the git commit the build was made from.
	Commit = ""
	// Date is when the build was made, in RFC 3339.
	Date = ""
)

func init() {
	// Local `go build` from a git checkout: fill in the commit from the
	// module build info so dev builds are still traceable.
	if Commit != "" {
		return
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				Commit = s.Value
			case "vcs.time":
				if Date == "" {
					Date = s.Value
				}
			}
		}
	}
}

// ShortCommit is the first 7 characters of Commit.
func ShortCommit() string {
	if len(Commit) > 7 {
		return Commit[:7]
	}
	return Commit
}

// String describes the build for logs and the UI, for example
// "1.2.0 (3f9c2ab)" or "dev (3f9c2ab)".
func String() string {
	v := strings.TrimPrefix(Version, "v")
	if c := ShortCommit(); c != "" {
		return v + " (" + c + ")"
	}
	return v
}
