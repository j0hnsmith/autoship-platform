package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

func runIn(args ...string) (code int, stdout, stderr string) {
	var out, err bytes.Buffer
	code = run(args, &out, &err)
	return code, out.String(), err.String()
}

// TestApps runs the command on every fixture and compares all of its output.
func TestApps(t *testing.T) {
	apps := filepath.Join(root, "testdata", "apps")
	seen := map[string]bool{}
	for _, kind := range []string{"valid", "invalid"} {
		entries, err := os.ReadDir(filepath.Join(apps, kind))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			fixture := kind + "/" + e.Name()
			seen[fixture] = true
			t.Run(fixture, func(t *testing.T) {
				want, ok := wantApp[fixture]
				if !ok {
					t.Fatal("no expected output in want_test.go")
				}
				dir := filepath.Join(apps, kind, e.Name())
				code, stdout, stderr := runIn("app", dir)
				got := strings.TrimSuffix(strings.ReplaceAll(stderr, dir+string(filepath.Separator), ""), "\n")
				if got != want {
					t.Errorf("messages:\n%s\nwant:\n%s", got, want)
				}
				wantCode, wantOut := exitInvalid, ""
				if kind == "valid" {
					wantCode, wantOut = exitOK, "name="+nameIn(t, dir)+"\n"
				}
				if code != wantCode || stdout != wantOut {
					t.Errorf("exit %d, stdout %q; want %d, %q", code, stdout, wantCode, wantOut)
				}
				if kind == "invalid" && strings.Count(stderr, "error: ") != 1 {
					t.Errorf("a fixture must be wrong in one way only:\n%s", stderr)
				}
			})
		}
	}
	for fixture := range wantApp {
		if !seen[fixture] {
			t.Errorf("%s is in want_test.go but has no folder", fixture)
		}
	}
}

func nameIn(t *testing.T, dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "autoship.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^name: *([a-z0-9-]+)`).FindSubmatch(data)
	if m == nil {
		t.Fatal("no name in the fixture")
	}
	return string(m[1])
}

// TestRegistryFile checks the real namespaces.yaml: valid, and strict fails
// exactly while it has blanks.
func TestRegistryFile(t *testing.T) {
	file := filepath.Join(root, "namespaces.yaml")
	code, stdout, stderr := runIn("registry", file)
	if code != exitOK || stderr != "" {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		if line != "" && !strings.HasPrefix(line, "blank: ") {
			t.Errorf("unexpected line %q", line)
		}
	}
	wantStrict := exitOK
	if stdout != "" {
		wantStrict = exitInvalid
	}
	if code, _, _ := runIn("registry", "--strict", file); code != wantStrict {
		t.Errorf("--strict: exit %d, want %d", code, wantStrict)
	}
}

func TestRegistryStrict(t *testing.T) {
	blanks := filepath.Join(root, "testdata", "registry", "blanks.yaml")
	full := filepath.Join(root, "testdata", "registry", "full.yaml")

	code, stdout, stderr := runIn("registry", blanks)
	wantOut := "blank: " + blanks + ":6: namespaces.personal.fly_org\n" +
		"blank: " + blanks + ":10: namespaces.personal.cloudflare.zones\n" +
		"blank: " + blanks + ":15: namespaces.personal.apps[shop].github_repo.id\n"
	if code != exitOK || stdout != wantOut || stderr != "" {
		t.Errorf("blanks: exit %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	code, stdout, stderr = runIn("registry", "--strict", blanks)
	wantErr := "error: " + blanks + ": 3 values are still blank (TODO), and --strict allows none\n"
	if code != exitInvalid || stdout != wantOut || stderr != wantErr {
		t.Errorf("blanks --strict: exit %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	if code, stdout, stderr := runIn("registry", "--strict", full); code != exitOK || stdout != "" || stderr != "" {
		t.Errorf("full --strict: exit %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"deploy"},
		{"app"},
		{"app", "--strict"},
		{"app", "a", "b"},
		{"registry", "--unknown"},
		{"registry", "namespaces.yaml", "--strict"}, // must not be ignored
	} {
		if code, stdout, stderr := runIn(args...); code != exitUsage || stdout != "" || !strings.Contains(stderr, "usage:") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}
