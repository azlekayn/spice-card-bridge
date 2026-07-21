package main

/*
#cgo pkg-config: libpcsclite
#include <stdlib.h>
#include <stdint.h>
#include <winscard.h>
#include <string.h>
*/
import "C"

import (
	"encoding/hex"
	"fmt"
	"strings"
	"unsafe"
)

// PCSC wraps a single PC/SC (pcscd) context for talking to readers like the
// ACR122U-A9.
type PCSC struct {
	ctx C.SCARDCONTEXT
}

// OpenPCSC establishes a new PC/SC context. Requires pcscd to be running.
func OpenPCSC() (*PCSC, error) {
	var ctx C.SCARDCONTEXT
	rv := C.SCardEstablishContext(C.SCARD_SCOPE_SYSTEM, nil, nil, &ctx)
	if rv != C.SCARD_S_SUCCESS {
		return nil, fmt.Errorf("SCardEstablishContext failed: 0x%x", uint32(rv))
	}
	return &PCSC{ctx: ctx}, nil
}

// Close releases the PC/SC context.
func (p *PCSC) Close() {
	C.SCardReleaseContext(p.ctx)
}

// ListReaders returns the names of all currently attached PC/SC readers.
func (p *PCSC) ListReaders() ([]string, error) {
	var needed C.DWORD
	rv := C.SCardListReaders(p.ctx, nil, nil, &needed)
	if rv != C.SCARD_S_SUCCESS {
		return nil, fmt.Errorf("SCardListReaders (size query) failed: 0x%x", uint32(rv))
	}
	if needed == 0 {
		return nil, nil
	}

	buf := make([]byte, needed)
	rv = C.SCardListReaders(p.ctx, nil, (*C.char)(unsafe.Pointer(&buf[0])), &needed)
	if rv != C.SCARD_S_SUCCESS {
		return nil, fmt.Errorf("SCardListReaders failed: 0x%x", uint32(rv))
	}

	// mszReaders is a sequence of null-terminated strings, terminated by an
	// extra empty string (i.e. a double null at the very end).
	var readers []string
	for _, part := range strings.Split(string(buf), "\x00") {
		if part != "" {
			readers = append(readers, part)
		}
	}
	return readers, nil
}

// WaitForStateChange blocks (up to timeoutMs) waiting for reader's card
// presence to change, returning the resulting event-state flags
// (SCARD_STATE_PRESENT etc). Pass currentState from the previous call (or 0
// / SCARD_STATE_UNAWARE the first time) so pcscd only wakes us on an actual
// change rather than reporting the current state immediately every time.
func (p *PCSC) WaitForStateChange(reader string, currentState uint32, timeoutMs uint32) (uint32, error) {
	cReader := C.CString(reader)
	defer C.free(unsafe.Pointer(cReader))

	var state C.SCARD_READERSTATE
	state.szReader = cReader
	state.dwCurrentState = C.DWORD(currentState)

	rv := C.SCardGetStatusChange(p.ctx, C.DWORD(timeoutMs), &state, 1)
	if rv != C.SCARD_S_SUCCESS {
		return 0, fmt.Errorf("SCardGetStatusChange failed: 0x%x", uint32(rv))
	}
	return uint32(state.dwEventState), nil
}

// getUidApdu is the standard PC/SC "Get Data" pseudo-APDU for retrieving a
// contactless card's UID. Supported by the ACR122U-A9 and virtually every
// other PC/SC contactless reader -- the same command `pcsc_scan` uses.
var getUidApdu = []byte{0xFF, 0xCA, 0x00, 0x00, 0x00}

// ReadUID connects to reader, reads the presented card's UID, and
// disconnects. Returns the UID as an uppercase hex string (no separators).
func (p *PCSC) ReadUID(reader string) (string, error) {
	cReader := C.CString(reader)
	defer C.free(unsafe.Pointer(cReader))

	var card C.SCARDHANDLE
	var activeProtocol C.DWORD
	rv := C.SCardConnect(p.ctx, cReader, C.SCARD_SHARE_SHARED,
		C.SCARD_PROTOCOL_ANY, &card, &activeProtocol)
	if rv != C.SCARD_S_SUCCESS {
		return "", fmt.Errorf("SCardConnect failed: 0x%x", uint32(rv))
	}
	defer C.SCardDisconnect(card, C.SCARD_LEAVE_CARD)

	var sendPci *C.SCARD_IO_REQUEST
	switch activeProtocol {
	case C.SCARD_PROTOCOL_T0:
		sendPci = &C.g_rgSCardT0Pci
	case C.SCARD_PROTOCOL_T1:
		sendPci = &C.g_rgSCardT1Pci
	default:
		sendPci = &C.g_rgSCardT1Pci
	}

	sendBuf := (*C.uint8_t)(unsafe.Pointer(&getUidApdu[0]))
	recvBuf := make([]byte, 64)
	recvLen := C.DWORD(len(recvBuf))

	rv = C.SCardTransmit(card, sendPci, sendBuf, C.DWORD(len(getUidApdu)),
		nil, (*C.uint8_t)(unsafe.Pointer(&recvBuf[0])), &recvLen)
	if rv != C.SCARD_S_SUCCESS {
		return "", fmt.Errorf("SCardTransmit failed: 0x%x", uint32(rv))
	}

	n := int(recvLen)
	if n < 4 {
		return "", fmt.Errorf("card response too short (%d bytes)", n)
	}
	// Last two bytes are SW1/SW2 -- 0x90 0x00 means success.
	if recvBuf[n-2] != 0x90 || recvBuf[n-1] != 0x00 {
		return "", fmt.Errorf("card did not return UID (SW=%02X%02X)", recvBuf[n-2], recvBuf[n-1])
	}

	return strings.ToUpper(hex.EncodeToString(recvBuf[:n-2])), nil
}
