//go:build integration

package testkit

import (
	"io"
	"net"
	"sync"
	"testing"
)

// FreePort returns 127.0.0.1:<port> of a port that is closed.
func FreePort(t testing.TB) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("testkit.FreePort: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("testkit.FreePort close: %v", err)
	}
	return addr
}

// Forwarder relays each TCP connection on its listen address to a target address.
type Forwarder struct {
	t          testing.TB
	listenAddr string
	targetAddr string

	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
}

// NewForwarder builds a forwarder that is closed until Open is called.
func NewForwarder(t testing.TB, listenAddr, targetAddr string) *Forwarder {
	t.Helper()
	forwarder := &Forwarder{t: t, listenAddr: listenAddr, targetAddr: targetAddr, conns: make(map[net.Conn]struct{})}
	t.Cleanup(forwarder.Close)
	return forwarder
}

// Open listens on the listen address and relays every connection to the target.
func (f *Forwarder) Open() {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listener != nil {
		return
	}
	listener, err := net.Listen("tcp", f.listenAddr)
	if err != nil {
		f.t.Fatalf("testkit.Forwarder.Open: %v", err)
	}
	f.listener = listener
	go f.accept(listener)
}

func (f *Forwarder) accept(listener net.Listener) {
	for {
		inbound, err := listener.Accept()
		if err != nil {
			return
		}
		outbound, err := net.Dial("tcp", f.targetAddr)
		if err != nil {
			_ = inbound.Close()
			continue
		}
		f.mu.Lock()
		f.conns[inbound] = struct{}{}
		f.conns[outbound] = struct{}{}
		f.mu.Unlock()
		go relay(inbound, outbound)
		go relay(outbound, inbound)
	}
}

func relay(dst, src net.Conn) {
	_, _ = io.Copy(dst, src)
	_ = dst.Close()
	_ = src.Close()
}

// Close stops the listener and the open relays.
func (f *Forwarder) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listener != nil {
		_ = f.listener.Close()
		f.listener = nil
	}
	for conn := range f.conns {
		_ = conn.Close()
	}
	f.conns = make(map[net.Conn]struct{})
}
