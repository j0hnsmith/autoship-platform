package restorecheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// txid is a Litestream transaction ID, 16 hex digits in its output.
type txid uint64

func (t txid) String() string { return fmt.Sprintf("%016x", uint64(t)) }

func parseTXID(s string) (txid, error) {
	n, err := strconv.ParseUint(s, 16, 64)
	if err != nil || n == 0 || len(s) != 16 {
		return 0, errors.New("litestream printed a transaction ID this check does not understand")
	}
	return txid(n), nil
}

// file is one of a replica's files: the changes of transactions min to max.
type file struct {
	level    int
	min, max txid
}

func (f file) key() string {
	return fmt.Sprintf("%s/%04x/%s-%s.ltx", prefix, f.level, f.min, f.max)
}

func maxTXID(files []file) txid {
	var highest txid
	for _, f := range files {
		highest = max(highest, f.max)
	}
	return highest
}

func (c *Checker) replicaURL(bucket string) string {
	// Unless told otherwise, Litestream uses path style for any endpoint it is given.
	q := url.Values{"endpoint": {c.Endpoint}, "region": {"auto"}, "forcePathStyle": {strconv.FormatBool(c.pathStyle)}}
	return (&url.URL{Scheme: "s3", Host: bucket, Path: "/" + prefix, RawQuery: q.Encode()}).String()
}

func (c *Checker) list(ctx context.Context, dir, bucket string) ([]file, error) {
	out, err := c.litestream(ctx, dir, "ltx", "-level", "all", "-json", c.replicaURL(bucket))
	if err != nil {
		return nil, fmt.Errorf("the bucket cannot be listed: %w", err)
	}
	var listed []struct {
		Level   int    `json:"level"`
		MinTXID string `json:"min_txid"`
		MaxTXID string `json:"max_txid"`
	}
	if err := json.Unmarshal(withoutLogs(out), &listed); err != nil {
		return nil, errors.New("litestream printed a list of files this check does not understand")
	}
	files := make([]file, 0, len(listed))
	for _, l := range listed {
		lo, err := parseTXID(l.MinTXID)
		if err != nil {
			return nil, err
		}
		hi, err := parseTXID(l.MaxTXID)
		if err != nil {
			return nil, err
		}
		files = append(files, file{level: l.Level, min: lo, max: hi})
	}
	return files, nil
}

// restore writes the newest backup to path, checks it with PRAGMA
// integrity_check and returns the last transaction in it. It never asks for
// -if-replica-exists, which turns "no backup" into success.
func (c *Checker) restore(ctx context.Context, dir, bucket, path string) (txid, error) {
	out, err := c.litestream(ctx, dir, "restore", "-integrity-check", "full", "-json", "-o", path, c.replicaURL(bucket))
	if err != nil {
		// SQLite's findings name tables and indexes, so they stay out of the log.
		if strings.Contains(err.Error(), "integrity check") {
			return 0, errors.New("the backup was restored, but the database in it is corrupt: PRAGMA integrity_check did not answer ok")
		}
		return 0, fmt.Errorf("the restore failed: %w", err)
	}
	var result struct {
		TXID           string `json:"txid"`
		IntegrityCheck string `json:"integrity_check"`
	}
	if err := json.Unmarshal(withoutLogs(out), &result); err != nil {
		return 0, errors.New("litestream printed a restore result this check does not understand")
	}
	if result.IntegrityCheck != "full" {
		return 0, errors.New("litestream did not say that it ran the full integrity check")
	}
	if result.TXID == "" {
		return 0, errors.New("litestream restored an old v0.3 backup, not the v0.5 one")
	}
	return parseTXID(result.TXID)
}

// litestream runs the program with nothing from this process's environment but
// the key, and returns what it printed.
func (c *Checker) litestream(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Litestream, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + dir,
		"TMPDIR=" + dir,
		"LITESTREAM_ACCESS_KEY_ID=" + c.AccessKeyID,
		"LITESTREAM_SECRET_ACCESS_KEY=" + c.SecretAccessKey,
	}
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return nil, fmt.Errorf("litestream could not be run: %s", c.public(err.Error()))
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	last := strings.TrimPrefix(lines[len(lines)-1], "Error: ")
	if last == "" {
		last = err.Error()
	}
	return nil, errors.New(c.public(last))
}

// withoutLogs drops the log lines that litestream ltx prints among its JSON.
func withoutLogs(out []byte) []byte {
	var kept []byte
	for line := range bytes.Lines(out) {
		if !bytes.HasPrefix(line, []byte("time=")) {
			kept = append(kept, line...)
		}
	}
	return kept
}

// public makes another program's message fit for one line of a public log.
func (c *Checker) public(s string) string {
	for _, key := range []string{c.SecretAccessKey, c.AccessKeyID} {
		if key != "" {
			s = strings.ReplaceAll(s, key, "***")
		}
	}
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400]) + "..."
	}
	return s
}
