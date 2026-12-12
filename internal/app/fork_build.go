package app

import (
	_ "embed"
	"strings"
)

// forkBuild is which build of the fork this is, "<run number> <commit>",
// written by the fork's release workflow (siyu-build.yml) before it builds;
// "dev" in a build of one's own. Every build of a version says the same
// version: this tells them apart, in the log and under 关于 (fork, after
// the review of build-21).
//
//go:embed fork_build.txt
var forkBuild string

// forkBuildNote is forkBuild in words: "build 22 (abc1234)", or "dev build".
func forkBuildNote() string {
	f := strings.Fields(forkBuild)
	switch len(f) {
	case 0:
		return "dev build"
	case 1:
		if f[0] == "dev" {
			return "dev build"
		}
		return "build " + f[0]
	}
	return "build " + f[0] + " (" + f[1] + ")"
}
