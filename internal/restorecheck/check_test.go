package restorecheck

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// stub is a stand-in for litestream: it prints the files next to it. The real
// program is tested by tests/restore_check_test.sh.
const stub = `#!/bin/sh
d=${0%/*}
echo "$*" >>"$d/calls"
env >"$d/env"
for f in "$d/$1".*; do
	case $f in
	*.out) /bin/cat "$f" ;;
	*.err) /bin/cat "$f" >&2; exit 1 ;;
	*.hang) exec /bin/sleep 60 ;;
	esac
done
`

type store struct {
	dir     string
	headers map[string][]byte // by path
	status  int
	paths   []string
	checker *Checker
}

const (
	testKey    = "made-up-key"
	testSecret = "made-up-secret"
	testHost   = "bkt.fly.storage.tigris.dev" // where the bucket "bkt" is
)

func newStore(t *testing.T) *store {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	s := &store{dir: t.TempDir(), headers: map[string][]byte{}}
	if err := os.WriteFile(filepath.Join(s.dir, "litestream"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	answer := func(w http.ResponseWriter, r *http.Request) {
		s.paths = append(s.paths, r.Method+" "+r.URL.Path)
		b, ok := s.headers[r.URL.Path]
		switch {
		case r.URL.Host != testHost || r.Host != testHost:
			w.WriteHeader(http.StatusMisdirectedRequest)
		case !strings.Contains(r.Header.Get("Authorization"), testKey):
			w.WriteHeader(http.StatusForbidden)
		case s.status != 0:
			w.WriteHeader(s.status)
		case !ok:
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusPartialContent)
			w.Write(b)
		}
	}
	c, err := New(Checker{Endpoint: TigrisEndpoint, AccessKeyID: testKey, SecretAccessKey: testSecret,
		Litestream: filepath.Join(s.dir, "litestream"), Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = transport(func(r *http.Request) *http.Response {
		w := httptest.NewRecorder()
		answer(w, r)
		return w.Result()
	})
	s.checker = c
	return s
}

// transport answers requests without a network.
type transport func(*http.Request) *http.Response

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r), nil }

func (s *store) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// add puts a file in the bucket and returns its line for the listing.
func (s *store) add(level int, lo, hi uint64, at time.Time) string {
	f := file{level: level, min: txid(lo), max: txid(hi)}
	b := make([]byte, ltxHeaderSize)
	copy(b, "LTX1")
	binary.BigEndian.PutUint64(b[16:], lo)
	binary.BigEndian.PutUint64(b[24:], hi)
	binary.BigEndian.PutUint64(b[32:], uint64(at.UnixMilli()))
	s.headers["/"+f.key()] = b
	return fmt.Sprintf(`{"level":%d,"min_txid":"%s","max_txid":"%s"}`, level, f.min, f.max)
}

func (s *store) good(t *testing.T) time.Time {
	t.Helper()
	old := time.Now().Add(-50 * time.Hour).Truncate(time.Millisecond).UTC()
	s.write(t, "ltx.out", "time=now level=INFO msg=hello\n["+strings.Join([]string{
		s.add(0, 1, 1, old.Add(-time.Hour)),
		s.add(0, 2, 2, old),
		s.add(1, 1, 2, old),
		s.add(9, 1, 2, time.Now()), // a snapshot taken today of old data
	}, ",")+"]\n")
	s.write(t, "restore.out", `{"txid":"0000000000000002","integrity_check":"full"}`)
	return old
}

func TestAgeIsTheOldestTimeOfTheNewestChange(t *testing.T) {
	s := newStore(t)
	old := s.good(t)
	got, err := s.checker.Check(context.Background(), "bkt")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(old) {
		t.Errorf("got %s, want %s: a snapshot must not make an old backup look fresh", got, old)
	}

	calls, _ := os.ReadFile(filepath.Join(s.dir, "calls"))
	if strings.Contains(string(calls), "-if-replica-exists") {
		t.Error("-if-replica-exists hides a missing backup")
	}
	for _, line := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
		if cmd, _, _ := strings.Cut(line, " "); cmd != "ltx" && cmd != "restore" {
			t.Errorf("litestream %s was run: only ltx and restore are known to only read", cmd)
		}
	}
	for _, p := range s.paths {
		if !strings.HasPrefix(p, "GET ") {
			t.Errorf("%s: only GET may be sent", p)
		}
	}
	assertNothingLeft(t)
}

func TestLitestreamGetsOnlyTheKey(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "someone-elses")
	s := newStore(t)
	s.good(t)
	if _, err := s.checker.Check(context.Background(), "bkt"); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(s.dir, "env"))
	if strings.Contains(string(env), "AWS_") {
		t.Error("an AWS_ variable reached litestream, which prefers it to LITESTREAM_")
	}
	if !strings.Contains(string(env), "LITESTREAM_SECRET_ACCESS_KEY="+testSecret) {
		t.Error("litestream did not get the key")
	}
}

func TestFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T, *store)
		want  string
	}{
		{"no backup", func(t *testing.T, s *store) { s.write(t, "ltx.out", "[]") }, "there is no backup in the bucket"},
		{"listing refused", func(t *testing.T, s *store) {
			s.write(t, "ltx.err", "time=now level=INFO\nError: 403 for "+testSecret+"\n")
		}, "the bucket cannot be listed: 403 for ***"},
		{"listing not JSON", func(t *testing.T, s *store) { s.write(t, "ltx.out", "what?") }, "does not understand"},
		{"restore fails", func(t *testing.T, s *store) { s.write(t, "restore.err", "Error: no such file\n") }, "the restore failed: no such file"},
		{"corrupt", func(t *testing.T, s *store) {
			s.write(t, "restore.err", "Error: post-restore integrity check: integrity check failed: row 3 missing from index patients_name\n")
		}, "PRAGMA integrity_check did not answer ok"},
		{"integrity check not run", func(t *testing.T, s *store) {
			s.write(t, "restore.out", `{"txid":"0000000000000002","integrity_check":"none"}`)
		}, "did not say that it ran the full integrity check"},
		{"restore says nothing", func(t *testing.T, s *store) { s.write(t, "restore.out", "") }, "does not understand"},
		{"old v0.3 backup", func(t *testing.T, s *store) { s.write(t, "restore.out", `{"txid":"","integrity_check":"full"}`) }, "v0.3"},
		{"restore stops short", func(t *testing.T, s *store) {
			s.write(t, "restore.out", `{"txid":"0000000000000001","integrity_check":"full"}`)
		}, "the restore stopped at transaction 0000000000000001"},
		{"age refused", func(_ *testing.T, s *store) { s.status = http.StatusForbidden }, "the store answered 403"},
		{"age file gone", func(_ *testing.T, s *store) { clear(s.headers) }, "the backup changed while it was being read"},
		{"not a Litestream file", func(_ *testing.T, s *store) {
			for _, b := range s.headers {
				copy(b, "XXXX")
			}
		}, "does not start as a Litestream file should"},
		{"from the future", func(_ *testing.T, s *store) {
			s.checker.now = func() time.Time { return time.Now().Add(-100 * time.Hour) }
		}, "is in the future"},
		{"hangs", func(t *testing.T, s *store) {
			s.checker.Timeout = 300 * time.Millisecond
			os.Remove(filepath.Join(s.dir, "restore.out"))
			s.write(t, "restore.hang", "")
		}, "not finished within the time limit of 300ms"},
		{"no program", func(_ *testing.T, s *store) { s.checker.Litestream = filepath.Join(s.dir, "none") }, "litestream could not be run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			s.good(t)
			tt.setup(t, s)
			_, err := s.checker.Check(context.Background(), "bkt")
			if err == nil {
				t.Fatal("passed")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %q, want %q in it", err, tt.want)
			}
			if strings.Contains(err.Error(), testSecret) || strings.Contains(err.Error(), "patients_name") {
				t.Errorf("%q must not be printed in a public log", err)
			}
			assertNothingLeft(t)
		})
	}
}

// The app writes while its backup is checked: the age is then that of what was
// restored, not of what was listed first.
func TestNewerChangeDuringTheCheck(t *testing.T) {
	s := newStore(t)
	s.good(t)
	s.write(t, "restore.out", `{"txid":"0000000000000003","integrity_check":"full"}`)
	if _, err := s.checker.Check(context.Background(), "bkt"); err == nil {
		t.Error("passed without knowing the age of transaction 3")
	}
	at := time.Now().Add(-time.Minute).Truncate(time.Millisecond).UTC()
	s.write(t, "ltx.out", "["+s.add(0, 2, 2, at.Add(-time.Hour))+","+s.add(0, 3, 3, at)+"]")
	got, err := s.checker.Check(context.Background(), "bkt")
	if err != nil || !got.Equal(at) {
		t.Errorf("got %s, %v; want %s", got, err, at)
	}
}

func TestEndpoint(t *testing.T) {
	for endpoint, ok := range map[string]bool{
		TigrisEndpoint:             true,
		"http://127.0.0.1:20150":   true,
		"http://example.com":       false,
		"http://localhost.evil.uk": false,
		"https://a:b@example.com":  false,
		"https://example.com/x":    false,
		"fly.storage.tigris.dev":   false,
		"":                         false,
	} {
		if _, err := New(Checker{Endpoint: endpoint}); (err == nil) != ok {
			t.Errorf("%q: got %v, want accepted: %v", endpoint, err, ok)
		}
	}
}

// endpoints are the two kinds of endpoint, and where a bucket "bkt" is in each.
var endpoints = []struct {
	endpoint, host, path string
	pathStyle            string
}{
	{TigrisEndpoint, "bkt.fly.storage.tigris.dev", "/", "false"},
	{"https://s3.example.com:8443/", "bkt.s3.example.com:8443", "/", "false"},
	{"http://127.0.0.1:20150", "127.0.0.1:20150", "/bkt/", "true"},
	{"http://[::1]:20150", "[::1]:20150", "/bkt/", "true"},
}

func TestAgeRequestAddress(t *testing.T) {
	const key = "db/0000/0000000000000001-0000000000000001.ltx"
	for _, tt := range endpoints {
		t.Run(tt.endpoint, func(t *testing.T) {
			c, err := New(Checker{Endpoint: tt.endpoint, AccessKeyID: testKey, SecretAccessKey: testSecret})
			if err != nil {
				t.Fatal(err)
			}
			var sent *http.Request
			c.http.Transport = transport(func(r *http.Request) *http.Response {
				sent = r
				w := httptest.NewRecorder()
				w.Write(make([]byte, ltxHeaderSize))
				return w.Result()
			})
			if _, _, err := c.get(context.Background(), "bkt", key); err != nil {
				t.Fatal(err)
			}
			if sent.URL.Host != tt.host || sent.URL.Path != tt.path+key {
				t.Errorf("sent to host %q, path %q; want %q, %q", sent.URL.Host, sent.URL.Path, tt.host, tt.path+key)
			}
			if want, _, _ := strings.Cut(tt.endpoint, "://"); sent.URL.Scheme != want {
				t.Errorf("sent with %s, want %s", sent.URL.Scheme, want)
			}
			// The signature covers the Host header, so it must be the address's.
			if sent.Host != sent.URL.Host || !strings.Contains(sent.Header.Get("Authorization"), "SignedHeaders=host;") {
				t.Errorf("signed for host %q, sent to %q", sent.Host, sent.URL.Host)
			}
		})
	}
}

func TestReplicaURL(t *testing.T) {
	for _, tt := range endpoints {
		t.Run(tt.endpoint, func(t *testing.T) {
			c, err := New(Checker{Endpoint: tt.endpoint})
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(c.replicaURL("bkt"))
			if err != nil {
				t.Fatal(err)
			}
			if u.Scheme != "s3" || u.Host != "bkt" || u.Path != "/db" {
				t.Errorf("%s: want s3://bkt/db", u)
			}
			want := url.Values{"endpoint": {strings.TrimSuffix(tt.endpoint, "/")}, "region": {"auto"}, "forcePathStyle": {tt.pathStyle}}
			if got := u.Query(); !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestTempDirRemovesWhatAKilledRunLeft(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	used, remove, err := tempDir()
	if err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(os.TempDir(), tempPrefix+"left")
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for _, d := range []string{used, left} {
		if err := os.Chtimes(d, old, old); err != nil {
			t.Fatal(err)
		}
	}
	_, remove2, err := tempDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("a killed run's folder was kept")
	}
	if _, err := os.Stat(used); err != nil {
		t.Error("a running check's folder was removed")
	}
	if remove() != nil || remove2() != nil {
		t.Error("the folders were not removed")
	}
	assertNothingLeft(t)
}

func assertNothingLeft(t *testing.T) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), tempPrefix+"*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}
