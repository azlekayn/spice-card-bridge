package main

import (
	"bytes"
	"crypto/rc4"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// SpiceClient is a minimal client for the SpiceAPI protocol used by
// spicetools/bemanitools' SpiceAPI plugin. It speaks the same wire format as
// the reference Dart/Swift clients:
//
//   - each message is a JSON object followed by a single 0x00 byte
//   - {"id":N,"module":"...","function":"...","params":[...]}  ->  request
//   - {"id":N,"errors":[...],"data":[...]}                      <-  response
//   - optionally the whole byte stream (both directions, one shared
//     keystream) is RC4-encrypted
//   - on connect, the client authenticates with a static password (if any)
//     configured on the server, then immediately performs a
//     "control"/"session_refresh" call; the server returns a fresh session
//     password that replaces the static one (resetting the RC4 keystream)
//     for the rest of the connection
type SpiceClient struct {
	conn net.Conn

	mu     sync.Mutex // serializes requests; also guards cipher state
	cipher *rc4.Cipher
	nextID uint32

	readBuf bytes.Buffer
	timeout time.Duration
}

type request struct {
	ID       uint32        `json:"id"`
	Module   string        `json:"module"`
	Function string        `json:"function"`
	Params   []interface{} `json:"params"`
}

type response struct {
	ID     uint32        `json:"id"`
	Errors []interface{} `json:"errors"`
	Data   []interface{} `json:"data"`
}

// DialSpiceAPI connects to a SpiceAPI server at addr (host:port) using the
// given static password (may be "" if the server has no password
// configured), and performs the initial session_refresh handshake.
func DialSpiceAPI(addr, pass string, timeout time.Duration) (*SpiceClient, error) {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}

	c := &SpiceClient{
		conn:    conn,
		timeout: timeout,
	}

	if pass != "" {
		cipher, err := rc4.NewCipher([]byte(pass))
		if err != nil {
			conn.Close()
			return nil, fmt.Errorf("bad password: %w", err)
		}
		c.cipher = cipher
	}

	res, err := c.call("control", "session_refresh")
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("session_refresh: %w", err)
	}
	if len(res.Data) > 0 {
		if sessionPass, ok := res.Data[0].(string); ok && sessionPass != "" {
			cipher, err := rc4.NewCipher([]byte(sessionPass))
			if err != nil {
				conn.Close()
				return nil, fmt.Errorf("bad session password: %w", err)
			}
			c.cipher = cipher
		} else {
			// server has no password configured -- talk in plaintext
			c.cipher = nil
		}
	}

	return c, nil
}

func (c *SpiceClient) Close() error {
	return c.conn.Close()
}

// call sends a request and blocks for the matching response. Calls are
// serialized (one in flight at a time) so the shared RC4 keystream -- which
// covers both directions of the whole connection -- stays byte-for-byte in
// sync with the server's, exactly as the reference clients do by awaiting
// each request before sending the next.
func (c *SpiceClient) call(module, function string, params ...interface{}) (*response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if params == nil {
		params = []interface{}{}
	}

	id := atomic.AddUint32(&c.nextID, 1)
	req := request{ID: id, Module: module, Function: function, Params: params}

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, 0x00)

	if c.cipher != nil {
		c.cipher.XORKeyStream(payload, payload)
	}

	c.conn.SetWriteDeadline(time.Now().Add(c.timeout))
	if _, err := c.conn.Write(payload); err != nil {
		return nil, fmt.Errorf("write: %w", err)
	}

	res, err := c.readResponse(id)
	if err != nil {
		return nil, err
	}
	if len(res.Errors) > 0 {
		return res, fmt.Errorf("spiceapi error: %v", res.Errors[0])
	}
	return res, nil
}

// readResponse reads (and decrypts) from the socket, a chunk at a time,
// until a complete 0x00-delimited message with a matching id shows up.
// Any messages with a different id (shouldn't normally happen given calls
// are serialized) are discarded.
func (c *SpiceClient) readResponse(wantID uint32) (*response, error) {
	buf := make([]byte, 4096)
	c.conn.SetReadDeadline(time.Now().Add(c.timeout))

	for {
		// check if we already have a full message buffered
		if idx := bytes.IndexByte(c.readBuf.Bytes(), 0x00); idx >= 0 {
			msg := make([]byte, idx)
			copy(msg, c.readBuf.Bytes()[:idx])
			remaining := make([]byte, c.readBuf.Len()-idx-1)
			copy(remaining, c.readBuf.Bytes()[idx+1:])
			c.readBuf.Reset()
			c.readBuf.Write(remaining)

			var res response
			if err := json.Unmarshal(msg, &res); err != nil {
				return nil, fmt.Errorf("decode response: %w", err)
			}
			if res.ID == wantID {
				return &res, nil
			}
			// not ours -- keep looking (loop continues, may already have another buffered)
			continue
		}

		n, err := c.conn.Read(buf)
		if err != nil {
			return nil, fmt.Errorf("read: %w", err)
		}
		chunk := buf[:n]
		if c.cipher != nil {
			c.cipher.XORKeyStream(chunk, chunk)
		}
		c.readBuf.Write(chunk)
	}
}

// CardInsert reports a card swipe on the given player unit (0 = P1, 1 = P2)
// with the given 16-char hex card ID.
func (c *SpiceClient) CardInsert(unit int, cardID string) error {
	_, err := c.call("card", "insert", unit, cardID)
	return err
}

// InfoAVS returns the 3-character game model code (e.g. "LDJ" for IIDX) of
// whatever game is currently running, as reported by the SpiceAPI
// "info"/"avs" call -- the same call SpiceCompanion uses to identify the
// connected game.
func (c *SpiceClient) InfoAVS() (model string, err error) {
	res, err := c.call("info", "avs")
	if err != nil {
		return "", err
	}
	if len(res.Data) == 0 {
		return "", fmt.Errorf("info.avs returned no data")
	}
	avs, ok := res.Data[0].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("info.avs returned unexpected data shape")
	}
	model, _ = avs["model"].(string)
	return model, nil
}
