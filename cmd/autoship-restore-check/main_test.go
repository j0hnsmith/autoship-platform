package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// registryFile writes a registry with these apps in the personal namespace.
func registryFile(t *testing.T, apps ...string) string {
	t.Helper()
	text := `namespaces:
  personal:
    github: {owner: j0hnsmith, id: 118963}
    fly_org: TODO
    cloudflare: {account_id: TODO, access_team_domain: TODO, zones: TODO}
    apps: [` + strings.Join(apps, ", ") + `]
  batterysense:
    github: {owner: BatterySense, id: 369459078}
    fly_org: TODO
    cloudflare: {account_id: TODO, access_team_domain: TODO, zones: TODO}
    apps: []
`
	file := filepath.Join(t.TempDir(), "namespaces.yaml")
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func app(name, bucket, status string) string { return flyApp(name, "TODO", bucket, status) }

func flyApp(name, fly, bucket, status string) string {
	return "{name: " + name + ", github_repo: {name: TODO, id: TODO}, fly_app: " + fly + ", backup_bucket: " + bucket +
		", domain: TODO, access: TODO, status: " + status + "}"
}

func runWith(t *testing.T, env map[string]string, args ...string) (int, string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	var out bytes.Buffer
	// No test here may start a real litestream.
	args = append([]string{"-litestream", filepath.Join(t.TempDir(), "none")}, args...)
	code := run(context.Background(), args, func(k string) string { return env[k] }, &out, &out, untouched(t))
	return code, out.String()
}

var key = map[string]string{keyIDVar: "made-up-key", secretVar: "made-up-secret"}

func wantIn(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("want %q in:\n%s", w, out)
		}
	}
}

func TestNothingCheckedIsNotAPass(t *testing.T) {
	file := registryFile(t, app("blank", "TODO", "active"), app("stateless", `""`, "active"), app("stopping", "some-bucket", "retiring"))
	code, out := runWith(t, key, file)
	if code != exitFailed {
		t.Errorf("exit status %d, want %d", code, exitFailed)
	}
	wantIn(t, out,
		"warning: skipped: personal/blank: its backup is NOT checked",
		"not checked: personal/stateless: it has no database",
		"not checked: personal/stopping: its status is retiring",
		"NOTHING WAS CHECKED",
		"backups checked: 0")
}

func TestTheRepoRegistryIsRead(t *testing.T) {
	if _, out := runWith(t, nil, "../../namespaces.yaml"); !strings.Contains(out, "backups checked: ") {
		t.Errorf("no summary in:\n%s", out)
	}
}

func TestMissingKeyFailsEveryApp(t *testing.T) {
	file := registryFile(t, app("one", "bucket-one", "active"), app("two", "bucket-two", "active"), app("blank", "TODO", "active"))
	for _, env := range []map[string]string{nil, {keyIDVar: "made-up-key"}, {secretVar: "made-up-secret"}} {
		code, out := runWith(t, env, file)
		if code != exitFailed {
			t.Errorf("exit status %d, want %d", code, exitFailed)
		}
		wantIn(t, out, "FAILED: personal/one: bucket bucket-one: the read-only key is missing", "FAILED: personal/two: ", "skipped: personal/blank: ", "failed: 2")
	}
}

func TestOneFailureDoesNotHideTheNext(t *testing.T) {
	code, out := runWith(t, key, registryFile(t, app("one", "bucket-one", "active"), app("two", "bucket-two", "active")))
	if code != exitFailed {
		t.Errorf("exit status %d, want %d", code, exitFailed)
	}
	wantIn(t, out, "FAILED: personal/one: ", "FAILED: personal/two: ", "litestream could not be run", "backups checked: 2, of which good: 0, failed: 2")
}

func TestGitHubAnnotations(t *testing.T) {
	_, out := runWith(t, map[string]string{"GITHUB_ACTIONS": "true"}, registryFile(t, app("one", "bucket-one", "active"), app("blank", "TODO", "active")))
	wantIn(t, "\n"+out, "\n::warning::skipped: personal/blank", "\n::error::FAILED: personal/one")
}

func TestBadRegistryAndUsage(t *testing.T) {
	if code, out := runWith(t, key, registryFile(t, app("UPPER", "bucket-one", "active"))); code != exitFailed || !strings.Contains(out, "error: ") {
		t.Errorf("bad registry: exit status %d:\n%s", code, out)
	}
	if code, _ := runWith(t, key, "no-such-file"); code != exitFailed {
		t.Errorf("no registry: exit status %d", code)
	}
	for _, args := range [][]string{{"a", "b"}, {"-nonsense"}, {"-timeout", "0s"}, {"-endpoint", "http://example.com"},
		{"-wait", "-1s"}, {"-wait", "3"}, {"-wake-address", "http://example.com"}, {"-wake-address", "http://localhost:8080"},
		{"-wake-address", "https://a:b@example.com"}, {"-wake-address", "https://example.com/x"}, {"-wake-address", "fly.dev"}, {"-wake-address", ""}} {
		if code, _ := runWith(t, key, args...); code != exitUsage {
			t.Errorf("%v: exit status %d, want %d", args, code, exitUsage)
		}
	}
}

func TestAgeLimit(t *testing.T) {
	newest := time.Now().Add(-50 * time.Hour)
	if _, err := verdict(newest, 48*time.Hour); err == nil || !strings.Contains(err.Error(), "the backup is too old: its newest change is 50h") {
		t.Errorf("50 hours old with a limit of 48h: got %v", err)
	}
	for _, limit := range []time.Duration{0, 51 * time.Hour} {
		if s, err := verdict(newest, limit); err != nil || !strings.Contains(s, "its newest change is 50h") {
			t.Errorf("50 hours old with a limit of %s: got %q, %v", limit, s, err)
		}
	}
}
