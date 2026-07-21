// spice-card-bridge polls an ACR122U-A9 (or any other PC/SC contactless
// reader) for card taps and forwards them to a running SpiceAPI server as
// "card.insert" calls -- i.e. it makes a physical card reader behave like
// the card-swipe feature in SpiceCompanion.
package main

import (
	"flag"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

func main() {
	flag.Usage = printUsage

	host := flag.String("host", "127.0.0.1", "SpiceAPI host")
	port := flag.String("port", "1337", "SpiceAPI port")
	pass := flag.String("pass", "", "SpiceAPI password (blank if the server has none configured)")
	pollInterval := flag.Duration("poll", 2*time.Second, "how often to re-check for a reader if none is currently attached")
	connectRetry := flag.Duration("connect-retry", 3*time.Second, "how often to retry connecting to SpiceAPI while waiting for it to come up (e.g. before the game has launched), and while reconnecting if the connection drops mid-session")
	listReaders := flag.Bool("list-readers", false, "print the names of all attached PC/SC readers and exit (use this to find the exact names to pass to -reader/-p1-reader/-p2-reader)")

	// single-reader mode (unchanged from before)
	unit := flag.Int("unit", 0, "player unit to report the swipe as (0 = P1, 1 = P2). Ignored if -p1-reader/-p2-reader are used.")
	readerFilter := flag.String("reader", "", "substring to match against reader name. Ignored if -p1-reader/-p2-reader are used.")

	// two-reader mode: set both -p1-reader and -p2-reader to run one
	// process that watches two readers at once, each reporting as its own
	// player unit.
	p1Reader := flag.String("p1-reader", "", "substring matching the reader to use for player 1. Set this AND -p2-reader to enable two-reader mode (one process, two readers).")
	p1Unit := flag.Int("p1-unit", 0, "player unit to report player 1's taps as")
	p2Reader := flag.String("p2-reader", "", "substring matching the reader to use for player 2. Set this AND -p1-reader to enable two-reader mode.")
	p2Unit := flag.Int("p2-unit", 1, "player unit to report player 2's taps as")

	flag.Parse()

	if *listReaders {
		printReaders()
		return
	}

	if (*p1Reader == "") != (*p2Reader == "") {
		log.Fatalf("-p1-reader and -p2-reader must both be set to use two-reader mode (got -p1-reader=%q -p2-reader=%q)", *p1Reader, *p2Reader)
	}

	addr := *host + ":" + *port
	mgr := NewSpiceConnManager(addr, *pass, *connectRetry)
	defer mgr.Close()

	if *p1Reader != "" {
		// two-reader mode
		checkUnitsAgainstGame(mgr.Get(), *p1Unit, *p2Unit)

		done := make(chan struct{})
		go func() {
			watchReader("P1", mustOpenPCSC(), mgr, *p1Unit, *p1Reader, *pollInterval)
			close(done)
		}()
		go func() {
			watchReader("P2", mustOpenPCSC(), mgr, *p2Unit, *p2Reader, *pollInterval)
			close(done)
		}()
		<-done // watchReader never normally returns; if either does (fatal PCSC error), exit
		return
	}

	// single-reader mode
	checkUnitsAgainstGame(mgr.Get(), *unit)
	log.Printf("watching for card taps, reporting as player unit %d ...", *unit)
	watchReader("", mustOpenPCSC(), mgr, *unit, *readerFilter, *pollInterval)
}

func printUsage() {
	fmt.Fprintf(flag.CommandLine.Output(), `spice-card-bridge polls an ACR122U-A9 (or any other PC/SC contactless
reader) via pcscd and forwards card taps to a running SpiceAPI server as
"card.insert" calls -- i.e. it makes a physical card reader behave like
SpiceCompanion's card-swipe feature.

USAGE:

  Find out what readers are attached (do this first if you have more than one):

    spice-card-bridge -list-readers

  One reader, reporting as player 1:

    spice-card-bridge -host 127.0.0.1 -port 1337 -pass yourSpiceApiPassword -unit 0

  One reader, no password configured on the server:

    spice-card-bridge -pass "" -unit 0

  Two readers, one process, P1 and P2 at once (see -list-readers for the exact names):

    spice-card-bridge -pass yourSpiceApiPassword \
      -p1-reader "00 00" -p1-unit 0 \
      -p2-reader "01 00" -p2-unit 1

  Launching before the game has finished loading is fine -- it waits and
  retries the SpiceAPI connection (see -connect-retry), and reconnects
  automatically if the connection later drops.

FLAGS:

`)
	flag.PrintDefaults()
}

func mustOpenPCSC() *PCSC {
	pcsc, err := OpenPCSC()
	if err != nil {
		log.Fatalf("could not open PC/SC context (is pcscd running?): %v", err)
	}
	return pcsc
}

func printReaders() {
	pcsc := mustOpenPCSC()
	defer pcsc.Close()

	readers, err := pcsc.ListReaders()
	if err != nil {
		log.Fatalf("could not list readers: %v", err)
	}
	if len(readers) == 0 {
		log.Println("no readers found -- is it plugged in, and is pcscd running?")
		return
	}
	log.Println("attached readers:")
	for i, r := range readers {
		log.Printf("  [%d] %s", i, r)
	}
	log.Println(`pass all or part of one of these names to -reader (or -p1-reader/-p2-reader) to pin the bridge to that specific reader`)
}

// watchReader watches a single PC/SC reader forever, reporting card taps to
// SpiceAPI as the given unit. label is a short prefix ("P1"/"P2") used in
// log output when running in two-reader mode; pass "" for single-reader
// mode. pcsc should be a context opened just for this call (each concurrent
// watcher needs its own PC/SC context -- see mustOpenPCSC callers).
func watchReader(label string, pcsc *PCSC, mgr *SpiceConnManager, unit int, readerFilter string, pollInterval time.Duration) {
	prefix := ""
	if label != "" {
		prefix = "[" + label + "] "
	}

	var reader string
	cardPresent := false

	for {
		if reader == "" {
			r, err := pickReader(pcsc, readerFilter)
			if err != nil || r == "" {
				if err != nil {
					log.Printf("%swaiting for reader: %v", prefix, err)
				}
				time.Sleep(pollInterval)
				continue
			}
			reader = r
			log.Printf("%susing reader: %s", prefix, reader)
		}

		state, err := pcsc.WaitForStateChange(reader, 0, 2000)
		if err != nil {
			log.Printf("%slost reader (%v), rescanning...", prefix, err)
			reader = ""
			cardPresent = false
			time.Sleep(pollInterval)
			continue
		}

		present := state&stateScardPresent != 0

		if present && !cardPresent {
			cardPresent = true
			uid, err := pcsc.ReadUID(reader)
			if err != nil {
				log.Printf("%scould not read card UID: %v", prefix, err)
				continue
			}
			cardID := normalizeCardID(uid)
			if cardID == "" {
				log.Printf("%signoring card with unexpected UID format: %q", prefix, uid)
				continue
			}
			log.Printf("%scard tapped: %s -> reporting as %s (unit %d)", prefix, uid, cardID, unit)

			spice := mgr.Get()
			if err := spice.CardInsert(unit, cardID); err != nil {
				log.Printf("%scard.insert failed: %v", prefix, err)
				if isConnectionError(err) {
					log.Printf("%sSpiceAPI connection lost -- waiting to reconnect...", prefix)
					mgr.Reconnect(spice)
				}
			}
		} else if !present {
			cardPresent = false
		}
	}
}

// isConnectionError reports whether err came from a transport-level failure
// (socket write/read/timeout) as opposed to an application-level SpiceAPI
// error response (e.g. bad params) -- only the former warrants reconnecting.
func isConnectionError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "write:") || strings.Contains(msg, "read:")
}

const stateScardPresent = 0x0020

func pickReader(pcsc *PCSC, filter string) (string, error) {
	readers, err := pcsc.ListReaders()
	if err != nil {
		return "", err
	}
	if len(readers) == 0 {
		return "", nil
	}
	if filter == "" {
		return readers[0], nil
	}
	for _, r := range readers {
		if strings.Contains(strings.ToLower(r), strings.ToLower(filter)) {
			return r, nil
		}
	}
	return "", nil
}

var hexRe = regexp.MustCompile(`^[0-9A-F]+$`)

// normalizeCardID mirrors the ID normalization SpiceCompanion applies to
// cards read over NFC/PC-SC: reverse the byte order for ISO-15693 (E004)
// cards, then trim/zero-pad to the fixed 16 hex-char card ID SpiceAPI
// expects. Returns "" if uid isn't a valid even-length hex string.
func normalizeCardID(uid string) string {
	uid = strings.TrimPrefix(strings.ToUpper(uid), "0X")
	if len(uid)%2 != 0 || !hexRe.MatchString(uid) {
		return ""
	}

	id := uid
	if strings.HasSuffix(uid, "04E0") {
		var b strings.Builder
		for i := len(uid) - 2; i >= 0; i -= 2 {
			b.WriteString(uid[i : i+2])
		}
		id = b.String()
	}

	if len(id) > 16 {
		id = id[:16]
	}
	for len(id) < 16 {
		id += "0"
	}
	return id
}
