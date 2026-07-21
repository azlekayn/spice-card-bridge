package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"log"
	"net"
	"os"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:19191", "listen address")
	startDelay := flag.Duration("start-delay", 0, "wait this long before starting to listen (simulates game not launched yet)")
	dropAfter := flag.Int("drop-after", 0, "close the connection after N card.insert calls (0 = never)")
	avsModel := flag.String("avs-model", "LDJ", "model code to return from info.avs (e.g. LDJ = IIDX, KFC = single-reader example)")
	flag.Parse()

	if *startDelay > 0 {
		log.Printf("mock server: sleeping %s before listening...", *startDelay)
		time.Sleep(*startDelay)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("mock server: listening on %s", *addr)

	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		log.Printf("mock server: client connected")
		go handle(conn, *dropAfter, *avsModel)
	}
}

func handle(conn net.Conn, dropAfter int, avsModel string) {
	defer conn.Close()
	var buf bytes.Buffer
	tmp := make([]byte, 4096)
	inserts := 0

	readMsg := func() map[string]interface{} {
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
			log.Printf("mock server: client disconnected")
			return
		}
		module, _ := req["module"].(string)
		fn, _ := req["function"].(string)
		log.Printf("mock server: got %s.%s params=%v", module, fn, req["params"])

		if module == "control" && fn == "session_refresh" {
			// no static password in this test -> plaintext session, empty session pass
			writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{""}})
			continue
		}
		if module == "info" && fn == "avs" {
			writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{
				map[string]interface{}{
					"model": avsModel, "dest": "J", "spec": "A", "rev": "A", "ext": "2024010100",
				},
			}})
			continue
		}
		if module == "card" && fn == "insert" {
			inserts++
			writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{}, "data": []interface{}{"ok"}})
			if dropAfter > 0 && inserts >= dropAfter {
				log.Printf("mock server: dropping connection after %d insert(s) (simulated game crash/restart)", inserts)
				conn.Close()
				os.Exit(0)
			}
			continue
		}
		writeMsg(map[string]interface{}{"id": req["id"], "errors": []interface{}{"unknown"}, "data": []interface{}{}})
	}
}
