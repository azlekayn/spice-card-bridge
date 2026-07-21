package main

import "log"

// playerCountMap is the known number of physical/emulated card readers per
// game, keyed by the 3-character AVS model code (from an "info"/"avs"
// SpiceAPI call). This is copied directly from SpiceCompanion's
// lib/views/resources.dart -- it's how that app decides whether to even
// show a P2 option, since whether a game actually initializes a second ICCA
// card unit is baked into the game itself, not something detectable at
// request time.
//
// Games not in this table default to 2 (SpiceCompanion does the same),
// since most titles not explicitly known to be single-reader do support
// two players.
var playerCountMap = map[string]int{
	"000": 2, // for debugging purposes
	"KFC": 1,
	"LDJ": 2,
	"J44": 1,
	"K44": 1,
	"L44": 1,
	"KDM": 1,
	"NBT": 1,
	"I36": 1,
	"MBR": 1,
	"M39": 1,
	"KGG": 1,
	"JGT": 1,
	"PIX": 1,
	"R66": 1, // actually has 4 players but only one reader
	"M32": 2, // guitars have 2 readers, drums only one
	"KDX": 2,
	"MDX": 2,
	"PAN": 1,
	"LMA": 1,
	"MMD": 1,
}

func getPlayerCount(model string) int {
	if n, ok := playerCountMap[model]; ok {
		return n
	}
	return 2
}

// checkUnitAgainstGame queries the running game's model and warns (but
// doesn't stop) if -unit doesn't make sense for it -- e.g. -unit 1 against
// a game known to only ever initialize one card reader, which is exactly
// the "both readers register as the same player" symptom: the game will
// simply never look at the second unit's flag.
func checkUnitAgainstGame(spice *SpiceClient, unit int) {
	checkUnitsAgainstGame(spice, unit)
}

// checkUnitsAgainstGame is like checkUnitAgainstGame but reports on however
// many units are in play in one go (used in two-reader mode, so you get a
// single "detected game model" line rather than one per reader).
func checkUnitsAgainstGame(spice *SpiceClient, units ...int) {
	model, err := spice.InfoAVS()
	if err != nil {
		log.Printf("could not query game info (%v) -- skipping P1/P2 sanity check", err)
		return
	}
	if model == "" {
		log.Printf("game info returned no model code yet (game still booting?) -- skipping P1/P2 sanity check")
		return
	}

	count := getPlayerCount(model)
	log.Printf("detected game model: %s (known reader count: %d)", model, count)

	for _, unit := range units {
		if unit > 0 && count <= 1 {
			log.Printf("WARNING: unit %d in use, but %s is known to only initialize ONE card reader -- "+
				"the game will not look at a second unit's card, no matter what this tool sends. "+
				"This isn't fixable from this tool's side; it needs the game itself to expose a second reader.",
				unit, model)
		}
	}
}
