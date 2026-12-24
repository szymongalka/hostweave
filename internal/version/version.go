// SPDX-License-Identifier: AGPL-3.0-or-later

// Package version identifies the running build.
package version

import "runtime/debug"

// number is the release taken from the Git tag; the Makefile sets it.
var number string

// String returns the release and commit, for example "26.12.0-rc.1 (d1fee50)", or only the commit.
func String() string {
	var commit, dirty string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision":
				commit = s.Value[:min(7, len(s.Value))]
			case s.Key == "vcs.modified" && s.Value == "true":
				dirty = ".dirty"
			}
		}
	}
	return format(number, commit, dirty)
}

func format(number, commit, dirty string) string {
	switch {
	case commit == "" && number == "":
		return "unknown"
	case commit == "":
		return number
	case number == "":
		return commit + dirty
	}
	return number + " (" + commit + dirty + ")"
}
