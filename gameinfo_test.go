package main

import "testing"

func TestGetPlayerCount(t *testing.T) {
	cases := []struct {
		model string
		want  int
	}{
		{"LDJ", 2}, // known dual-reader title
		{"KFC", 1}, // known single-reader title
		{"ZZZ", 2}, // unknown model -> defaults to 2, matching SpiceCompanion's behavior
		{"", 2},
	}
	for _, c := range cases {
		if got := getPlayerCount(c.model); got != c.want {
			t.Errorf("getPlayerCount(%q) = %d, want %d", c.model, got, c.want)
		}
	}
}

func TestInfoAVS(t *testing.T) {
	addr := mockSpiceServerWithModel(t, "LDJ")
	c, err := DialSpiceAPI(addr, "", 2000000000)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	model, err := c.InfoAVS()
	if err != nil {
		t.Fatalf("InfoAVS: %v", err)
	}
	if model != "LDJ" {
		t.Errorf("InfoAVS() model = %q, want %q", model, "LDJ")
	}
}
