package restorecheck

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// pipes is a listener without a port: a server behind dial.
type pipes chan net.Conn

func (p pipes) Accept() (net.Conn, error) {
	if c, ok := <-p; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}
func (p pipes) Close() error   { return nil }
func (p pipes) Addr() net.Addr { return &net.UnixAddr{} }

func (p pipes) dial(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	p <- server
	return client, nil
}

// Go's own client repeats a request when a reused connection breaks.
func TestWakeRequestsOnce(t *testing.T) {
	var lost atomic.Int32
	listener := make(pipes)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lost/healthz" {
			lost.Add(1)
			panic(http.ErrAbortHandler) // closes the connection without an answer
		}
	})}
	go server.Serve(listener)
	defer close(listener)

	transport := wakeTransport()
	transport.DialContext = listener.dial
	w, err := NewWaker("http://127.0.0.1:8080", transport)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Wake(t.Context(), "fine"); got != http.StatusOK {
		t.Errorf("got %d, want 200", got)
	}
	if got := w.Wake(t.Context(), "lost"); got != 0 {
		t.Errorf("got %d, want 0 for no answer", got)
	}
	if n := lost.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestWakeTransport(t *testing.T) {
	w, err := NewWaker(FlyAddress, nil)
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := w.http.Transport.(*http.Transport)
	if !ok || !tr.DisableKeepAlives || tr.Proxy != nil || tr.Protocols == nil || tr.Protocols.HTTP2() {
		t.Errorf("%+v: want no reused connection, no proxy and no HTTP/2", w.http.Transport)
	}
}

func TestWakeTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // its clock is not the real one
		w, err := NewWaker(FlyAddress, hangs{})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if got := w.Wake(t.Context(), "app"); got != 0 {
			t.Errorf("got %d, want 0", got)
		}
		if d := time.Since(start); d != 2*time.Minute {
			t.Errorf("gave up after %s, want 2m: a start may take 90s, and the workflow's time limit counts on 2m", d)
		}
	})
}

type hangs struct{}

func (hangs) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}
