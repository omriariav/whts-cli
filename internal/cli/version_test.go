package cli

import (
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionString(t *testing.T) {
	const rev = "d1dc99c1688c42e45311bce693cb4b26e664413d"
	vcs := func(modified string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: modified}}
	}
	build := func(v string, s []debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/omriariav/whts-cli", Version: v}, Settings: s}
	}
	for _, tc := range []struct {
		name     string
		override string
		info     *debug.BuildInfo
		want     string
	}{
		{"go install @v0.1.0", "dev", build("v0.1.0", nil), "v0.1.0"},
		{"go install @v0.2.0-rc.1", "dev", build("v0.2.0-rc.1", nil), "v0.2.0-rc.1"},
		{"local build at the tag", "dev", build("v0.1.0", vcs("false")), "v0.1.0 d1dc99c1688c"},
		{"local build, untagged", "dev", build("v0.0.0-20261217082111-d1dc99c1688c", vcs("false")), "dev d1dc99c1688c"},
		{"local build after a tag", "dev", build("v0.1.1-0.20261217082111-d1dc99c1688c", vcs("false")), "dev d1dc99c1688c"},
		{"after a pre-release tag", "dev", build("v0.2.0-rc.1.0.20261217082111-d1dc99c1688c", vcs("false")), "dev d1dc99c1688c"},
		{"uncommitted changes", "dev", build("v0.0.0-20261217082111-d1dc99c1688c+dirty", vcs("true")), "dev d1dc99c1688c-dirty"},
		{"go run or test", "dev", build("(devel)", nil), "dev"},
		{"no build info", "dev", nil, "dev"},
		{"-X override", "v0.1.0", build("(devel)", vcs("false")), "v0.1.0 d1dc99c1688c"},
		{"go install @latest pseudo", "dev", build("v0.0.0-20261217082111-d1dc99c1688c", nil), "dev"},
	} {
		if got := versionString(tc.override, tc.info); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestVersionOutput(t *testing.T) {
	code, out, errb := runCLI(t, "--version")
	line, _, _ := strings.Cut(out, "\n")
	if code != 0 || errb != "" || !strings.HasPrefix(line, "whts ") || !strings.Contains(line, " (go") {
		t.Errorf("exit %d stderr %q first line %q", code, errb, line)
	}
}
