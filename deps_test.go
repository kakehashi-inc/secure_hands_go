package main

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// libcModule is the C library that modernc.org/sqlite is generated against.
const libcModule = "modernc.org/libc"

// libcUsers are the modules whose requirement of libcModule must be the one
// that the build selects.
var libcUsers = []string{"modernc.org/sqlite", "github.com/pressly/goose/v3"}

// TestModerncLibcVersion checks that the selected version of modernc.org/libc
// is the highest version that the selected modernc.org/sqlite and goose
// require. The SQLite driver is generated against one libc version, so a
// libc that some other module raises above it, or one that is lowered, is
// rejected here instead of failing at run time.
func TestModerncLibcVersion(t *testing.T) {
	selected := map[string]string{}
	out := goOutput(t, append([]string{"list", "-m"}, append(libcUsers, libcModule)...)...)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			selected[f[0]] = f[1]
		}
	}
	libc := selected[libcModule]
	if libc == "" {
		t.Fatalf("go list -m does not show %s: %q", libcModule, out)
	}

	required := ""
	for _, line := range strings.Split(goOutput(t, "mod", "graph"), "\n") {
		from, to, ok := strings.Cut(line, " ")
		if !ok || !strings.HasPrefix(to, libcModule+"@") {
			continue
		}
		for _, user := range libcUsers {
			if from == user+"@"+selected[user] {
				if v := strings.TrimPrefix(to, libcModule+"@"); required == "" || compareSemver(v, required) > 0 {
					required = v
				}
			}
		}
	}
	if required == "" {
		t.Fatalf("no module of %v requires %s", libcUsers, libcModule)
	}
	if libc != required {
		t.Errorf("%s is %s, but the highest version that %v require is %s; select it with go get %s@%s", libcModule, libc, libcUsers, required, libcModule, required)
	}
}

// goOutput runs the go command with args and returns its standard output.
func goOutput(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("go", args...).Output()
	if err != nil {
		t.Fatalf("go %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// compareSemver compares the versions a and b of the form vMAJOR.MINOR.PATCH
// with an optional pre-release suffix, and returns -1, 0 or 1. A version
// with a pre-release suffix is lower than the same version without one.
func compareSemver(a, b string) int {
	coreA, preA, _ := strings.Cut(strings.TrimPrefix(a, "v"), "-")
	coreB, preB, _ := strings.Cut(strings.TrimPrefix(b, "v"), "-")
	partsA, partsB := strings.Split(coreA, "."), strings.Split(coreB, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(partsA) {
			x, _ = strconv.Atoi(partsA[i])
		}
		if i < len(partsB) {
			y, _ = strconv.Atoi(partsB[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case preA == preB:
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	case preA < preB:
		return -1
	default:
		return 1
	}
}

func TestCompareSemver(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v1.80.2", "v1.80.1", 1},
		{"v1.80.1", "v1.80.2", -1},
		{"v1.80.2", "v1.80.2", 0},
		{"v1.9.0", "v1.10.0", -1},
		{"v2.0.0", "v1.99.99", 1},
		{"v1.0.0-rc1", "v1.0.0", -1},
		{"v1.0.0", "v1.0.0-rc1", 1},
		{"v0.0.0-20230129092748-24d4a6f8daec", "v0.0.0-20220101000000-000000000000", 1},
	} {
		if got := compareSemver(c.a, c.b); got != c.want {
			t.Errorf("compareSemver(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
