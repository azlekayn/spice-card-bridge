package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// mockSpiceServerLoop is a general-purpose mock server: it handles the
// initial session_refresh handshake (plaintext, no password) and then
// answers every subsequent request with a generic "ok", indefinitely, until
// the connection is closed. Useful for concurrency tests that fire many
// requests. Returns the listen address and a function to close the
// listener (simulating the server going away, for reconnect tests).
func mockSpiceServerLoop(t *testing.T) (addr string, closeServer func(), connCount *int32) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	var count int32

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(&count, 1)
			go func() {
				defer conn.Close()
				var buf bytes.Buffer
				tmp := make([]byte, 4096)
				for {
					if idx := bytes.IndexByte(buf.Bytes(), 0x00); idx >= 0 {
						msg := make([]byte, idx)
						copy(msg, buf.Bytes()[:idx])
						rest := make([]byte, buf.Len()-idx-1)
						copy(rest, buf.Bytes()[idx+1:])
						buf.Reset()
						buf.Write(rest)

						var req map[string]interface{}
						json.Unmarshal(msg, &req)

						module, _ := req["module"].(string)
						fn, _ := req["function"].(string)

						var data []interface{}
						if module == "control" && fn == "session_refresh" {
							// must be "" (no password configured) -- anything
							// else and the real client correctly switches to
							// RC4 encryption, which this mock doesn't speak.
							data = []interface{}{""}
						} else {
							data = []interface{}{"ok"}
						}

						resp := map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": data}
						b, _ := json.Marshal(resp)
						b = append(b, 0x00)
						conn.Write(b)
						continue
					}
					n, err := conn.Read(tmp)
					if err != nil {
						return
					}
					buf.Write(tmp[:n])
				}
			}()
		}
	}()

	return ln.Addr().String(), func() { ln.Close() }, &count
}

// TestSpiceConnManagerConcurrentCardInsert fires CardInsert calls from many
// goroutines at once through a single shared SpiceConnManager (simulating
// two reader-watcher goroutines both tapping cards around the same time)
// and confirms none of them error out or corrupt the shared connection.
// Run with -race to also catch any data races in SpiceClient/SpiceConnManager.
func TestSpiceConnManagerConcurrentCardInsert(t *testing.T) {
	addr, closeServer, _ := mockSpiceServerLoop(t)
	defer closeServer()

	mgr := NewSpiceConnManager(addr, "", 100*time.Millisecond)
	defer mgr.Close()

	const goroutines = 8
	const perGoroutine = 25

	var wg sync.WaitGroup
	errs := make(chan error, goroutines*perGoroutine)

	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				spice := mgr.Get()
				cardID := fmt.Sprintf("%016d", g*perGoroutine+i)
				if err := spice.CardInsert(g%2, cardID); err != nil {
					errs <- err
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("concurrent CardInsert error: %v", err)
	}
}

// TestSpiceConnManagerReconnectDedup simulates two goroutines both noticing
// the connection is bad at the same time and both calling Reconnect --
// only one should actually redial; the other should just pick up the
// client the first one already established.
func TestSpiceConnManagerReconnectDedup(t *testing.T) {
	addr, closeServer, connCount := mockSpiceServerLoop(t)

	mgr := NewSpiceConnManager(addr, "", 50*time.Millisecond)
	defer mgr.Close()

	if got := atomic.LoadInt32(connCount); got != 1 {
		t.Fatalf("expected 1 connection after initial dial, got %d", got)
	}

	badClient := mgr.Get()
	closeServer() // simulate the server going away

	// bring up a fresh listener on the SAME address so the retry succeeds
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("could not relisten on %s: %v", addr, err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(connCount, 1)
			go func() {
				defer conn.Close()
				buf := make([]byte, 4096)
				n, err := conn.Read(buf)
				if err != nil {
					return
				}
				var req map[string]interface{}
				json.Unmarshal(buf[:n-1], &req)
				resp := map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{""}}
				b, _ := json.Marshal(resp)
				b = append(b, 0x00)
				conn.Write(b)
			}()
		}
	}()
	defer ln.Close()

	var wg sync.WaitGroup
	results := make([]*SpiceClient, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = mgr.Reconnect(badClient)
		}(i)
	}
	wg.Wait()

	if results[0] != results[1] {
		t.Errorf("both concurrent Reconnect callers should get the same client, got %p and %p", results[0], results[1])
	}
	if results[0] == badClient {
		t.Errorf("Reconnect should have returned a new client, not the bad one")
	}
}
