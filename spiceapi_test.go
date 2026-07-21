package main

import (
	"bytes"
	"crypto/rc4"
	"encoding/json"
	"net"
	"testing"
	"time"
)

// mockSpiceServer emulates just enough of the real SpiceAPI server to
// exercise our client: it accepts one connection, handles the
// control/session_refresh handshake (switching to sessionPass, or staying
// plaintext if password is ""), then replies "ok" to any card/insert call.
func mockSpiceServer(t *testing.T, staticPass, sessionPass string) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var cipher *rc4.Cipher
		if staticPass != "" {
			cipher, _ = rc4.NewCipher([]byte(staticPass))
		}

		var buf bytes.Buffer
		readMsg := func() map[string]interface{} {
			tmp := make([]byte, 4096)
			for {
				if idx := bytes.IndexByte(buf.Bytes(), 0x00); idx >= 0 {
					msg := make([]byte, idx)
					copy(msg, buf.Bytes()[:idx])
					rest := make([]byte, buf.Len()-idx-1)
					copy(rest, buf.Bytes()[idx+1:])
					buf.Reset()
					buf.Write(rest)
					var m map[string]interface{}
					json.Unmarshal(msg, &m)
					return m
				}
				n, err := conn.Read(tmp)
				if err != nil {
					return nil
				}
				chunk := tmp[:n]
				if cipher != nil {
					cipher.XORKeyStream(chunk, chunk)
				}
				buf.Write(chunk)
			}
		}
		writeMsg := func(m map[string]interface{}) {
			b, _ := json.Marshal(m)
			b = append(b, 0x00)
			if cipher != nil {
				cipher.XORKeyStream(b, b)
			}
			conn.Write(b)
		}

		// session_refresh
		req := readMsg()
		if req == nil {
			return
		}
		var data []interface{}
		if sessionPass != "" {
			data = []interface{}{sessionPass}
		} else {
			data = []interface{}{""}
		}
		// encrypt this response with the OLD (static-password) cipher --
		// the switch to the new session cipher only takes effect for
		// messages *after* this one, matching the real client/server.
		writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": data})
		if sessionPass != "" {
			cipher, _ = rc4.NewCipher([]byte(sessionPass))
		} else {
			cipher = nil
		}

		// card/insert
		req = readMsg()
		if req == nil {
			return
		}
		writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{"ok"}})
	}()

	return ln.Addr().String()
}

// mockSpiceServerWithModel is like mockSpiceServer but also answers a
// subsequent info/avs call with the given model code, then keeps answering
// arbitrary card/insert calls after that.
func mockSpiceServerWithModel(t *testing.T, model string) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var buf bytes.Buffer
		readMsg := func() map[string]interface{} {
			tmp := make([]byte, 4096)
			for {
				if idx := bytes.IndexByte(buf.Bytes(), 0x00); idx >= 0 {
					msg := make([]byte, idx)
					copy(msg, buf.Bytes()[:idx])
					rest := make([]byte, buf.Len()-idx-1)
					copy(rest, buf.Bytes()[idx+1:])
					buf.Reset()
					buf.Write(rest)
					var m map[string]interface{}
					json.Unmarshal(msg, &m)
					return m
				}
				n, err := conn.Read(tmp)
				if err != nil {
					return nil
				}
				buf.Write(tmp[:n])
			}
		}
		writeMsg := func(m map[string]interface{}) {
			b, _ := json.Marshal(m)
			b = append(b, 0x00)
			conn.Write(b)
		}

		for {
			req := readMsg()
			if req == nil {
				return
			}
			module, _ := req["module"].(string)
			fn, _ := req["function"].(string)

			switch {
			case module == "control" && fn == "session_refresh":
				writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{""}})
			case module == "info" && fn == "avs":
				writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{
					map[string]interface{}{"model": model, "dest": "J", "spec": "A", "rev": "A", "ext": "2024010100"},
				}})
			default:
				writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{"ok"}})
			}
		}
	}()

	return ln.Addr().String()
}

func TestSpiceClientPlaintext(t *testing.T) {
	addr := mockSpiceServer(t, "", "")
	c, err := DialSpiceAPI(addr, "", 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	if err := c.CardInsert(0, "0123456789ABCDEF"); err != nil {
		t.Fatalf("card insert: %v", err)
	}
}

func TestSpiceClientWithPasswordAndSessionRefresh(t *testing.T) {
	addr := mockSpiceServer(t, "hunter2", "ephemeral-session-key")
	c, err := DialSpiceAPI(addr, "hunter2", 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	if err := c.CardInsert(1, "FEDCBA9876543210"); err != nil {
		t.Fatalf("card insert: %v", err)
	}
}
