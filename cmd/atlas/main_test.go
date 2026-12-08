package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListenExplicitBusyPortFails(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	if ln, existing, err := listen(port); err == nil {
		_ = ln.Close()
		t.Fatalf("explicit busy port: want an error, got listener (existing=%q)", existing)
	}
}

// freePort: a loopback port nothing listens on right now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// The default port is injected: the real 4720 may hold the owner's or
// another session's atlas, which made this test fail with a nil listener.
func TestListenFreePort(t *testing.T) {
	port := freePort(t)
	ln, existing, err := listenWith(0, port)
	if err != nil {
		t.Fatalf("listenWith(0, %d): %v", port, err)
	}
	if ln == nil {
		t.Fatalf("no listener (existing=%q)", existing)
	}
	defer ln.Close()
	if existing != "" || ln.Addr().String() != fmt.Sprintf("127.0.0.1:%d", port) {
		t.Fatalf("existing=%q addr=%s", existing, ln.Addr())
	}
}

// Default port held by something that is not atlas: fall back to any free port.
func TestListenDefaultBusyFallsBack(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	ln, existing, err := listenWith(0, port)
	if err != nil || ln == nil {
		t.Fatalf("want fallback listener, got ln=%v existing=%q err=%v", ln, existing, err)
	}
	defer ln.Close()
	if existing != "" || ln.Addr().(*net.TCPAddr).Port == port {
		t.Fatalf("existing=%q addr=%s", existing, ln.Addr())
	}
}

// Default port held by an atlas: reuse it instead of starting a second one.
func TestListenDefaultHeldByAtlas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"atlas","version":"x"}`))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	ln, existing, err := listenWith(0, port)
	if err != nil || ln != nil {
		t.Fatalf("want no listener, got ln=%v err=%v", ln, err)
	}
	if existing != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Fatalf("existing=%q", existing)
	}
}

func TestIsAtlas(t *testing.T) {
	atlas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"atlas","version":"x"}`))
	}))
	defer atlas.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"punisher"}`))
	}))
	defer other.Close()
	if !isAtlas(atlas.URL) || isAtlas(other.URL) {
		t.Fatal("isAtlas must recognise only atlas")
	}
}
