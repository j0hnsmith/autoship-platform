// Package restorecheck proves that an app's Litestream backup can be restored.
//
// It only reads the buckets: it runs litestream's ltx and restore commands and
// sends signed GET requests. Before that, a Waker sends each app one request, so
// that a stopped app starts. What both return is printed in a public log, so it
// names buckets, ages and reasons, never anything from inside a database.
package restorecheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// TigrisEndpoint is where every app's backups are.
const TigrisEndpoint = "https://fly.storage.tigris.dev"

// prefix is the template's convention: the replica is at s3://<bucket>/db.
const prefix = "db"

// clockSkew is how far in the future a backup's time may be.
const clockSkew = 5 * time.Minute

// Checker checks the backups that one read-only key can reach.
type Checker struct {
	Endpoint        string        // TigrisEndpoint, except in tests
	AccessKeyID     string        // of the read-only key
	SecretAccessKey string        // of the read-only key
	Litestream      string        // the litestream program
	Timeout         time.Duration // for one app, from start to end

	// Transport sends the requests; nil is the network. Only tests set it.
	Transport http.RoundTripper

	// pathStyle puts a bucket in the path of its address, not in the hostname.
	// Litestream and get both follow it, so that they reach the same place. Only
	// for a bucket with a dot in its name does Litestream keep path style anyway.
	pathStyle bool
	now       func() time.Time
	http      *http.Client
}

// New returns a Checker, or an error when the endpoint is not safe to use.
func New(c Checker) (*Checker, error) {
	base, isIP, err := baseAddress("endpoint", c.Endpoint)
	if err != nil {
		return nil, err
	}
	c.Endpoint = base
	// Tigris has said that it stops supporting path style for buckets made after
	// 19 February 2025 (https://www.tigrisdata.com/blog/virtual-hosted-urls/). An
	// IP address, as of a test server, has no room for a bucket's name.
	c.pathStyle = isIP
	c.now = time.Now
	c.http = &http.Client{
		Transport: c.Transport,
		// A signed request is for one address: never repeat it elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &c, nil
}

// baseAddress checks an address that names go in front of, and says whether its
// host is an IP address, which has no room for them.
func baseAddress(what, address string) (base string, isIP bool, err error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", false, fmt.Errorf("the %s must be https://<host>", what)
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && (u.Scheme != "http" || ip == nil || !ip.IsLoopback()) {
		return "", false, fmt.Errorf("the %s must use https (plain http only for a test server on 127.0.0.1)", what)
	}
	return u.Scheme + "://" + u.Host, ip != nil, nil
}

// Check restores the newest backup in a bucket into a temporary folder, has
// SQLite check the whole copy, deletes it, and returns the time of the newest
// change in the backup.
func (c *Checker) Check(ctx context.Context, bucket string) (newest time.Time, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	dir, remove, err := tempDir()
	if err != nil {
		return time.Time{}, err
	}
	defer func() { err = errors.Join(err, remove()) }()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("not finished within the time limit of %s", c.Timeout)
		}
	}()

	before, err := c.list(ctx, dir, bucket)
	if err != nil {
		return time.Time{}, err
	}
	if len(before) == 0 {
		return time.Time{}, fmt.Errorf("there is no backup in the bucket (nothing Litestream v0.5 wrote under %s/)", prefix)
	}

	restored, err := c.restore(ctx, dir, bucket, filepath.Join(dir, "restored.db"))
	if err != nil {
		return time.Time{}, err
	}
	if highest := maxTXID(before); restored < highest {
		return time.Time{}, fmt.Errorf("the restore stopped at transaction %s, but the bucket has up to %s", restored, highest)
	}
	// The copy is done with: do not keep it while asking for the age.
	if err := os.RemoveAll(filepath.Join(dir, "restored.db")); err != nil {
		return time.Time{}, errors.New("the restored copy could not be deleted")
	}

	// The app may still be writing: its newest files can be replaced by a merged
	// one between listing and reading them. A new list then settles it.
	files := before
	if restored > maxTXID(before) {
		files = nil
	}
	for range 3 {
		if files == nil {
			if files, err = c.list(ctx, dir, bucket); err != nil {
				return time.Time{}, err
			}
		}
		newest, err = c.changeTime(ctx, bucket, files, restored)
		if !errors.Is(err, errGone) {
			break
		}
		files = nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if newest.After(c.now().Add(clockSkew)) {
		return time.Time{}, fmt.Errorf("the backup's newest change is in the future (%s), so its age means nothing", newest.Format(time.RFC3339))
	}
	return newest, nil
}

// changeTime is when a transaction was replicated, from the files that end at
// it. Their own headers are read, because a listing only has upload times,
// which are newer than the data once Litestream has merged files. Of several
// files the oldest time counts: a snapshot is stamped with the time it was
// taken, so a daily snapshot would make an old backup look fresh.
func (c *Checker) changeTime(ctx context.Context, bucket string, files []file, id txid) (time.Time, error) {
	var oldest time.Time
	for _, f := range files {
		if f.max != id {
			continue
		}
		t, err := c.headerTime(ctx, bucket, f)
		if err != nil {
			return time.Time{}, err
		}
		if oldest.IsZero() || t.Before(oldest) {
			oldest = t
		}
	}
	if oldest.IsZero() {
		return time.Time{}, fmt.Errorf("%w: no file in the bucket ends at the restored transaction %s", errGone, id)
	}
	return oldest, nil
}
