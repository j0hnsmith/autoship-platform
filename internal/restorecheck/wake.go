package restorecheck

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// FlyAddress is where every app is, at <fly_app>.fly.dev.
const FlyAddress = "https://fly.dev"

// wakeTimeout covers a slow start: the template's health check allows a first
// start 90 seconds (fly.toml, grace_period). The rest is margin.
const wakeTimeout = 2 * time.Minute

// Waker starts stopped apps: Fly's proxy starts one when a request comes in.
type Waker struct {
	address string
	// inPath puts an app's name in the path of its address, not in the hostname.
	inPath bool
	http   *http.Client
}

// NewWaker returns a Waker, or an error when the address is not safe to use.
// transport is nil for the network; only tests set it.
func NewWaker(address string, transport http.RoundTripper) (*Waker, error) {
	base, isIP, err := baseAddress("wake address", address)
	if err != nil {
		return nil, err
	}
	if transport == nil {
		transport = wakeTransport()
	}
	return &Waker{address: base, inPath: isIP, http: &http.Client{
		Transport: transport,
		Timeout:   wakeTimeout,
		// Elsewhere is not this app's health page, and may be anyone's.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// wakeTransport sends a request once only: Go repeats one by itself when a
// reused connection breaks, and HTTP/2 has cases of its own. It also has no
// proxy from the environment, whose address can hold a password.
func wakeTransport() *http.Transport {
	var http1 http.Protocols
	http1.SetHTTP1(true)
	return &http.Transport{DisableKeepAlives: true, Protocols: &http1}
}

// Wake requests an app's health page once and returns the status, or 0 when
// there was no answer. It returns no error and no text, because the log is
// public and both can hold what the app sent.
func (w *Waker) Wake(ctx context.Context, app string) (status int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.url(app), nil)
	if err != nil {
		return 0
	}
	res, err := w.http.Do(req)
	if err != nil {
		return 0
	}
	res.Body.Close()
	return res.StatusCode
}

func (w *Waker) url(app string) string {
	if w.inPath {
		return w.address + "/" + app + "/healthz"
	}
	scheme, host, _ := strings.Cut(w.address, "://")
	return scheme + "://" + app + "." + host + "/healthz"
}
