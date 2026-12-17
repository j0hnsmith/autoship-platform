package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// untouched fails the test when a run uses the network or waits.
func untouched(t *testing.T) outside {
	return outside{
		transport: transport(func(r *http.Request) (*http.Response, error) {
			t.Errorf("a request to %s", r.URL)
			return nil, errors.New("no network in tests")
		}),
		sleep: func(context.Context, time.Duration) { t.Error("a wait") },
	}
}

// transport answers requests without a network or a port.
type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

// litestreamStub reports a good backup with one transaction in every bucket, and
// writes which bucket it read to the night's log. The real program is tested by
// tests/restore_check_test.sh.
const litestreamStub = `#!/bin/sh
for url; do :; done
bucket=${url#s3://}
echo "read ${bucket%%/*}" >>"${0%/*}/log"
case $1 in
ltx) echo '[{"level":0,"min_txid":"0000000000000001","max_txid":"0000000000000001"}]' ;;
restore) echo '{"txid":"0000000000000001","integrity_check":"full"}' ;;
esac
`

// night is a run in which every backup is good. Its log has every wake-up
// request, wait and read of a backup, in order.
type night struct {
	t      *testing.T
	dir    string
	answer func(*http.Request) (*http.Response, error) // to a wake-up request
}

func newNight(t *testing.T) *night {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	n := &night{t: t, dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(n.dir, "litestream"), []byte(litestreamStub), 0o755); err != nil {
		t.Fatal(err)
	}
	n.answer = func(*http.Request) (*http.Response, error) { return status(http.StatusOK), nil }
	return n
}

func status(code int) *http.Response {
	w := httptest.NewRecorder()
	w.WriteHeader(code)
	return w.Result()
}

func (n *night) note(line string) {
	// One short write to a file opened for appending: no line is ever split.
	f, err := os.OpenFile(filepath.Join(n.dir, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		n.t.Error(err)
		return
	}
	defer f.Close()
	f.WriteString(line + "\n")
}

// log leaves out only that one check reads its backup in several steps.
func (n *night) log() []string {
	b, _ := os.ReadFile(filepath.Join(n.dir, "log"))
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	return slices.CompactFunc(lines, func(a, b string) bool { return a == b && strings.HasPrefix(a, "read ") })
}

func (n *night) run(args ...string) (int, string) {
	n.t.Helper()
	header := make([]byte, 100) // of the stub's one file in each bucket
	copy(header, "LTX1")
	binary.BigEndian.PutUint64(header[16:], 1)
	binary.BigEndian.PutUint64(header[24:], 1)
	binary.BigEndian.PutUint64(header[32:], uint64(time.Now().Add(-time.Minute).UnixMilli()))

	world := outside{
		transport: transport(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Host, ".fly.storage.tigris.dev") {
				w := httptest.NewRecorder()
				w.Write(header)
				return w.Result(), nil
			}
			res, err := n.answer(r)
			n.note("wake " + r.Method + " " + r.URL.String())
			return res, err
		}),
		sleep: func(_ context.Context, d time.Duration) { n.note("wait " + d.String()) },
	}
	var out bytes.Buffer
	args = append([]string{"-litestream", filepath.Join(n.dir, "litestream")}, args...)
	code := run(context.Background(), args, func(k string) string { return key[k] }, &out, &out, world)
	return code, out.String()
}

func (n *night) wantLog(want ...string) {
	n.t.Helper()
	if got := n.log(); !slices.Equal(got, want) {
		n.t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestAllAppsAreWokenBeforeTheFirstBackup(t *testing.T) {
	n := newNight(t)
	// No app gets an answer before all three were requested, so waking them one
	// after another cannot pass.
	var requested atomic.Int32
	together := make(chan struct{})
	n.answer = func(r *http.Request) (*http.Response, error) {
		for name := range r.Header {
			t.Errorf("the header %s was sent", name)
		}
		if requested.Add(1) == 3 {
			close(together)
		}
		select {
		case <-together:
		case <-time.After(10 * time.Second):
			t.Error("the apps are not woken at the same time")
		}
		return status(http.StatusOK), nil
	}
	code, out := n.run(registryFile(t,
		flyApp("one", "fly-one", "bucket-one", "active"),
		flyApp("stopping", "fly-stopping", "bucket-stopping", "retiring"),
		flyApp("two", "fly-two", "bucket-two", "active"),
		flyApp("stateless", "fly-stateless", `""`, "active"),
		flyApp("blank", "fly-blank", "TODO", "active"),
		flyApp("three", "fly-three", "bucket-three", "active")))
	if code != exitOK {
		t.Errorf("exit status %d, want %d", code, exitOK)
	}

	log := n.log()
	slices.Sort(log[:min(3, len(log))]) // the wakes, which have no order among themselves
	want := []string{
		"wake GET https://fly-one.fly.dev/healthz",
		"wake GET https://fly-three.fly.dev/healthz",
		"wake GET https://fly-two.fly.dev/healthz",
		"wait 3m0s",
		"read bucket-one", "read bucket-two", "read bucket-three",
	}
	if !slices.Equal(log, want) {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(log, "\n  "), strings.Join(want, "\n  "))
	}
	wantIn(t, out, "awake: personal/one: ", "awake: personal/two: ", "awake: personal/three: ", "backups checked: 3, of which good: 3")
}

func TestAppThatDoesNotAnswerIsStillChecked(t *testing.T) {
	n := newNight(t)
	n.answer = func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "fly-silent.fly.dev":
			return nil, errors.New("made-up-marker")
		case "fly-broken.fly.dev":
			w := httptest.NewRecorder()
			w.Header().Set("X-Test", "made-up-marker")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.WriteString("made-up-marker")
			return w.Result(), nil
		}
		return status(http.StatusOK), nil
	}
	code, out := n.run(registryFile(t,
		flyApp("silent", "fly-silent", "bucket-silent", "active"),
		flyApp("unknown", "TODO", "bucket-unknown", "active"),
		flyApp("broken", "fly-broken", "bucket-broken", "active"),
		flyApp("fine", "fly-fine", "bucket-fine", "active")))
	if code != exitOK {
		t.Errorf("exit status %d, want %d: a warning alone must not fail the run", code, exitOK)
	}
	wantIn(t, out,
		"warning: maybe not awake: personal/silent: it did not answer",
		"warning: not woken: personal/unknown: its fly_app is still blank",
		"warning: maybe not awake: personal/broken: it answered with status 503",
		"awake: personal/fine: it answered",
		"ok: personal/silent: ", "ok: personal/unknown: ", "ok: personal/broken: ", "ok: personal/fine: ")
	if strings.Contains(out, "made-up-marker") {
		t.Errorf("what an app sent, or an error's text, is in the public log:\n%s", out)
	}
}

// The injected transport is under a real http.Client, which is what would
// follow a redirect.
func TestWakeFollowsNoRedirect(t *testing.T) {
	n := newNight(t)
	n.answer = func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "fly-one.fly.dev" {
			return status(http.StatusOK), nil
		}
		w := httptest.NewRecorder()
		http.Redirect(w, r, "https://made-up-marker.example.com/", http.StatusFound)
		return w.Result(), nil
	}
	code, out := n.run(registryFile(t, flyApp("one", "fly-one", "bucket-one", "active")))
	n.wantLog("wake GET https://fly-one.fly.dev/healthz", "wait 3m0s", "read bucket-one")
	if code != exitOK || strings.Contains(out, "made-up-marker") {
		t.Errorf("exit status %d:\n%s", code, out)
	}
	wantIn(t, out, "warning: maybe not awake: personal/one: it answered with status 302")
}

func TestWhenThereIsAWait(t *testing.T) {
	silent := func(*http.Request) (*http.Response, error) { return nil, errors.New("no answer") }
	one := flyApp("one", "fly-one", "bucket-one", "active")
	const wake = "wake GET https://fly-one.fly.dev/healthz"
	tests := []struct {
		name string
		args []string
		app  string
		want []string
	}{
		{"no answer: it may still be starting", nil, one, []string{wake, "wait 3m0s", "read bucket-one"}},
		{"another wait", []string{"-wait", "5s"}, one, []string{wake, "wait 5s", "read bucket-one"}},
		{"no wait", []string{"-wait", "0"}, one, []string{wake, "read bucket-one"}},
		{"another address", []string{"-wake-address", "http://127.0.0.1:8080"}, one,
			[]string{"wake GET http://127.0.0.1:8080/fly-one/healthz", "wait 3m0s", "read bucket-one"}},
		{"only a blank fly_app", nil, app("one", "bucket-one", "active"), []string{"read bucket-one"}},
		{"no app to check", nil, flyApp("one", "fly-one", "bucket-one", "retiring"), []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := newNight(t)
			n.answer = silent
			n.run(append(tt.args, registryFile(t, tt.app))...)
			n.wantLog(tt.want...)
		})
	}
}

// runWith fails the test on any request or wait.
func TestMissingKeyWakesNothing(t *testing.T) {
	file := registryFile(t, flyApp("one", "fly-one", "bucket-one", "active"))
	for _, env := range []map[string]string{nil, {keyIDVar: "made-up-key"}, {secretVar: "made-up-secret"}} {
		if code, _ := runWith(t, env, file); code != exitFailed {
			t.Errorf("exit status %d, want %d", code, exitFailed)
		}
	}
}

func TestSleepEndsWhenTheRunIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // its clock is not the real one
		start := time.Now()
		sleep(t.Context(), 3*time.Minute)
		if d := time.Since(start); d != 3*time.Minute {
			t.Errorf("waited %s, want 3m", d)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start = time.Now()
		sleep(ctx, 3*time.Minute)
		if d := time.Since(start); d != time.Second {
			t.Errorf("waited %s, want 1s: the run was cancelled then", d)
		}
	})
}
