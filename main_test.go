package main

import "testing"

func TestNormalizeCardID(t *testing.T) {
	if got := normalizeCardID("04A1B2C3"); got != "04A1B2C300000000" {
		t.Errorf("plain short UID: got %q", got)
	}
	if got := normalizeCardID("0x04a1b2c3"); got != "04A1B2C300000000" {
		t.Errorf("0x-prefixed lowercase UID: got %q", got)
	}
	if got := normalizeCardID("ZZZZ"); got != "" {
		t.Errorf("expected empty for invalid hex, got %q", got)
	}
	if got := normalizeCardID("ABC"); got != "" {
		t.Errorf("expected empty for odd-length hex, got %q", got)
	}

	// UID ending in 04E0 should be byte-reversed (ISO-15693 / E004 cards)
	// e.g. "0102030405E004E0" reversed byte-by-byte -> "E004E00504030201"
	in := "0102030405E004E0"
	want := "E004E00504030201"
	if got := normalizeCardID(in); got != want {
		t.Errorf("E004 reversal: normalizeCardID(%q) = %q, want %q", in, got, want)
	}

	// longer-than-16 UID should be truncated to the first 16 chars (after
	// any reversal)
	if got := normalizeCardID("0102030405060708090A"); got != "0102030405060708" {
		t.Errorf("truncation: got %q", got)
	}
}
