package main

import (
	"log"
	"sync"
	"time"
)

// SpiceConnManager holds the single shared SpiceClient connection used by
// all reader-watching goroutines. Card taps on either reader are cheap and
// infrequent, so one shared connection (protected by SpiceClient's own
// internal mutex -- see spiceapi.go) is all that's needed; this wrapper's
// job is just to make *reconnecting* safe when more than one goroutine
// might notice the connection is bad at the same time.
type SpiceConnManager struct {
	addr, pass    string
	retryInterval time.Duration

	mu     sync.Mutex
	client *SpiceClient
}

func NewSpiceConnManager(addr, pass string, retryInterval time.Duration) *SpiceConnManager {
	m := &SpiceConnManager{addr: addr, pass: pass, retryInterval: retryInterval}
	m.client = waitForSpiceAPI(addr, pass, retryInterval)
	return m
}

// Get returns the current client. The returned pointer is safe to use
// directly (SpiceClient serializes its own requests internally) -- just
// hang onto it for the duration of one call, then call Get again next time
// rather than caching it indefinitely, since Reconnect may replace it.
func (m *SpiceConnManager) Get() *SpiceClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.client
}

// Reconnect replaces the current client with a freshly (re)connected one.
// bad should be whatever client the caller observed failing -- if another
// goroutine already reconnected in the meantime (bad != the current
// client), this is a no-op and just returns the already-fresh client,
// avoiding two goroutines reconnecting at once.
func (m *SpiceConnManager) Reconnect(bad *SpiceClient) *SpiceClient {
	m.mu.Lock()
	defer m.mu.Unlock()

	if bad != m.client {
		// someone else already swapped it out from under us
		return m.client
	}

	bad.Close()
	m.client = waitForSpiceAPI(m.addr, m.pass, m.retryInterval)
	return m.client
}

func (m *SpiceConnManager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.client.Close()
}

// waitForSpiceAPI blocks, retrying every retryInterval, until it manages to
// connect (and complete the session handshake) with the SpiceAPI server.
// This is what lets you start spice-card-bridge before the game itself has
// finished launching -- it'll just sit there waiting.
func waitForSpiceAPI(addr, pass string, retryInterval time.Duration) *SpiceClient {
	log.Printf("connecting to SpiceAPI at %s ...", addr)
	attempt := 0
	for {
		attempt++
		spice, err := DialSpiceAPI(addr, pass, 3*time.Second)
		if err == nil {
			log.Printf("connected to SpiceAPI")
			return spice
		}
		if attempt == 1 {
			log.Printf("SpiceAPI not available yet (%v) -- waiting for it to come up, retrying every %s...", err, retryInterval)
		}
		time.Sleep(retryInterval)
	}
}
