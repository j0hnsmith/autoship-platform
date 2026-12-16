package restorecheck

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// errGone means that a file was in the list but is no longer in the bucket.
var errGone = errors.New("the backup changed while it was being read")

// ltxHeaderSize is the fixed start of every file Litestream v0.5 writes:
// "LTX1", and big-endian the first transaction at byte 16, the last one at 24
// and the time in milliseconds at 32 (github.com/superfly/ltx, Header).
const ltxHeaderSize = 100

// headerTime reads the time in a file's own header. Litestream has no command
// that prints it.
func (c *Checker) headerTime(ctx context.Context, bucket string, f file) (time.Time, error) {
	var b []byte
	var err error
	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return time.Time{}, ctx.Err()
			case <-time.After(time.Duration(try) * time.Second):
			}
		}
		var again bool
		if b, again, err = c.get(ctx, bucket, f.key()); !again {
			break
		}
	}
	if err != nil {
		return time.Time{}, err
	}
	ms := binary.BigEndian.Uint64(b[32:])
	if string(b[:4]) != "LTX1" || ms == 0 || ms > 1<<50 ||
		txid(binary.BigEndian.Uint64(b[16:])) != f.min || txid(binary.BigEndian.Uint64(b[24:])) != f.max {
		return time.Time{}, fmt.Errorf("the backup's age cannot be read: %s does not start as a Litestream file should", f.key())
	}
	return time.UnixMilli(int64(ms)).UTC(), nil
}

// objectURL is the address of an object in a bucket.
func (c *Checker) objectURL(bucket, key string) string {
	if c.pathStyle {
		return c.Endpoint + "/" + bucket + "/" + key
	}
	scheme, host, _ := strings.Cut(c.Endpoint, "://")
	return scheme + "://" + bucket + "." + host + "/" + key
}

// get reads the start of an object, and says whether a failure may pass.
func (c *Checker) get(ctx context.Context, bucket, key string) (b []byte, again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.objectURL(bucket, key), nil)
	if err != nil {
		return nil, false, errors.New("the backup's age cannot be read: bad address")
	}
	const noBody = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" // SHA-256 of nothing
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", ltxHeaderSize-1))
	req.Header.Set("X-Amz-Content-Sha256", noBody)
	key4 := aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey}
	err = v4.NewSigner().SignHTTP(ctx, key4, req, noBody, "s3", "auto", time.Now(),
		func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
	if err != nil {
		return nil, false, errors.New("the backup's age cannot be read: the request cannot be signed")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("the backup's age cannot be read: %s", c.public(err.Error()))
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return nil, false, errGone
	case res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent:
		again = res.StatusCode >= 500 || res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusTooManyRequests
		return nil, again, fmt.Errorf("the backup's age cannot be read: the store answered %d for %s", res.StatusCode, key)
	}
	b = make([]byte, ltxHeaderSize)
	if _, err := io.ReadFull(res.Body, b); err != nil {
		return nil, true, fmt.Errorf("the backup's age cannot be read: %s is cut short", key)
	}
	return b, false, nil
}
