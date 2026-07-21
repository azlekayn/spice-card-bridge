package main

import (
	"net"
	"testing"
	"time"
)

// TestWaitForSpiceAPI verifies that waitForSpiceAPI blocks and keeps
// retrying while nothing is listening yet, then successfully connects the
// moment a server starts up -- simulating starting the bridge before the
// game has launched.
func TestWaitForSpiceAPI(t *testing.T) {
	addr := "127.0.0.1:19192"

	done := make(chan *SpiceClient, 1)
	go func() {
		done <- waitForSpiceAPI(addr, "", 100*time.Millisecond)
	}()

	// give it a couple of failed attempts against a closed port first
	time.Sleep(350 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("waitForSpiceAPI returned before a server was even listening")
	default:
		// good, still waiting
	}

	// now start a minimal server and confirm it connects promptly
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go acceptAndHandshake(t, ln)

	select {
	case c := <-done:
		if c == nil {
			t.Fatal("waitForSpiceAPI returned a nil client")
		}
		c.Close()
	case <-time.After(3 * time.Second):
		t.Fatal("waitForSpiceAPI never connected after the server came up")
	}
}

// acceptAndHandshake accepts one connection and answers just enough of the
// SpiceAPI handshake (control/session_refresh, plaintext, no password) for
// DialSpiceAPI to succeed.
func acceptAndHandshake(t *testing.T, ln net.Listener) {
	conn, err := ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()

	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return
	}
	_ = buf[:n] // (we don't bother parsing the request id out for this test)

	// crude but sufficient: assume id 1 since it's the first request
	conn.Write([]byte(`{"id":1,"errors":[],"data":[""]}` + "\x00"))
}

func TestIsConnectionError(t *testing.T) {
	cases := []struct {
		errStr string
		want   bool
	}{
		{"write: broken pipe", true},
		{"read: connection reset by peer", true},
		{"spiceapi error: unknown module", false},
	}
	for _, c := range cases {
		got := isConnectionError(errStrError(c.errStr))
		if got != c.want {
			t.Errorf("isConnectionError(%q) = %v, want %v", c.errStr, got, c.want)
		}
	}
}

type errStrError string

func (e errStrError) Error() string { return string(e) }
