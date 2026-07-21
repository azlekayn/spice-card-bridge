# spice-card-bridge

FOR FULL TRANSPARENCY THIS IS AI AUTHORED, I AM UNFORTUNATELY NOT THIS SMART.

Polls an ACR122U-A9 (or any other PC/SC contactless reader) via `pcscd` and
forwards card taps to a running SpiceAPI server as `card.insert` calls --
i.e. it makes a physical reader behave like SpiceCompanion's card-swipe
feature.

## Build

Requires Go and PC/SC dev headers:

```bash
sudo apt install golang-go libpcsclite-dev pcscd
go build -o spice-card-bridge .
```

## Run

```bash
./spice-card-bridge -host 127.0.0.1 -port 1337 -pass yourSpiceApiPassword -unit 0
```

Flags:
  -host          SpiceAPI host (default 127.0.0.1)
  -port          SpiceAPI port (default 1337)
  -pass          SpiceAPI password; leave blank if the server has none configured
  -unit          player unit to report the swipe as, 0 = P1, 1 = P2 (default 0)
  -reader        substring to match a specific reader name if you have more than one attached
  -list-readers  print the names of all attached PC/SC readers and exit
  -poll          how often to recheck for a reader if none is attached (default 2s)
  -connect-retry how often to retry connecting while waiting for SpiceAPI to come up, and
                 while reconnecting if the connection drops mid-session (default 3s)

The bridge waits for SpiceAPI on startup (so it's fine to launch it before
the game has finished loading), and automatically reconnects if the
connection drops (e.g. the game restarts) -- both using the -connect-retry
interval.

Make sure `pcscd` is running (`systemctl status pcscd`) and the reader shows
up in `pcsc_scan` before troubleshooting this tool.

## Player 1 / Player 2 detection

On connect (and after any reconnect), the bridge queries `info.avs` to find
out which game is running, and checks it against the same known
game-model -> reader-count table SpiceCompanion itself uses
(`lib/views/resources.dart`'s `playerCountMap`). If you pass `-unit 1` but
the connected game is known to only ever initialize a single card reader,
you'll get a warning like:

```
detected game model: KFC (known reader count: 1)
WARNING: -unit 1 requested, but KFC is known to only initialize ONE card
reader -- the game will not look at a second unit's card, no matter what
this tool sends.
```

This can't be fixed from this tool's side -- whether a game exposes a
second card reader is decided by the game itself during boot (it has to
initialize a second internal reader "unit"), not by what unit index gets
passed to `card.insert`. If you hit this, the specific game/title you're
running is a single-reader title (or needs some other in-game/operator
setting to expose a second reader) -- there's no bridge-side workaround.

## Two readers, one process (P1 + P2)

If you have two readers and want one running process to handle both
players, use `-p1-reader`/`-p1-unit` and `-p2-reader`/`-p2-unit` instead of
the single `-reader`/`-unit`:

```bash
./spice-card-bridge -host 127.0.0.1 -port 1337 -pass yourSpiceApiPassword \
  -p1-reader "00 00" -p1-unit 0 \
  -p2-reader "01 00" -p2-unit 1
```

Both `-p1-reader` and `-p2-reader` must be set together to enable this mode
(it's an error to set only one). Each reader gets its own PC/SC context and
its own goroutine watching it, so a card on one reader doesn't block
detection on the other; log lines are prefixed `[P1]`/`[P2]` so you can tell
them apart. Both readers share one SpiceAPI connection -- reconnects (see
below) are coordinated so only one side redials if the connection drops,
and the other picks up the same reconnected session.

Running two separate processes (one per reader, as before) still works
fine too, if you'd rather keep them fully independent.

## Finding your reader's name

If you have more than one reader plugged in:

```bash
./spice-card-bridge -list-readers
```

Then pass all or part of the name you want to `-reader` (or
`-p1-reader`/`-p2-reader`), e.g. `-reader "01 00"`.

## Tests

```bash
go test ./...
```

Covers card-ID normalization (hex validation, ISO-15693/E004 byte reversal,
padding), the SpiceAPI wire protocol (RC4 handshake + session_refresh, JSON
framing) against a mock server, the connect-wait/reconnect logic, and the
two-reader mode's shared-connection concurrency (safe concurrent
`card.insert` calls from both reader goroutines, and reconnect
de-duplication so two goroutines noticing a dead connection at once don't
both redial) -- run `go test -race ./...` to also check for data races. The
PC/SC reader code itself isn't covered by tests since it needs real
hardware -- verify against your ACR122U-A9 directly.

There's also a small standalone mock SpiceAPI server in `cmd/mockserver`,
handy for testing the wait/reconnect behavior without the actual game
running:

```bash
cd cmd/mockserver && go build -o mockserver .
./mockserver -addr 127.0.0.1:1337 -start-delay 5s          # simulate the game taking 5s to launch
./mockserver -addr 127.0.0.1:1337 -drop-after 3            # disconnects after the 3rd card.insert
./mockserver -addr 127.0.0.1:1337 -avs-model KFC            # simulate a single-reader game (triggers the P1/P2 warning)
```
