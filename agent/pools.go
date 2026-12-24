package main

import (
	"math"
	"slices"
	"strings"
)

// Libraries for Node ask for more random bytes than they need, keep them, and
// count how many are used. A copy gives out the same rest. When all are used,
// the library takes new ones by itself.

const mostPool = 1 << 18 // bytes

// pools are those that a library has in a variable, next to others of its scope.
var pools = []struct {
	kind, bytes, used string // the library, and the variables' names
	length            uint64 // or 0 when it depends on what was asked for
}{
	{"nanoid", "pool", "poolOffset", 0},             // 3.1.11 to 5
	{"uuid", "rnds8Pool", "poolPtr", 256},           // 8 to 13
	{"uid", "BUFFER", "IDX", 4096},                  // also @lukeed/uuid
	{"ws", "randomPool", "randomPoolPointer", 8192}, // these two mask what a client sends
	{"undici", "buffer", "bufIdx", 8192},
}

// nodeOwn are Node's own variables of that shape, which nodeCaches finds.
var nodeOwn = []string{"randomCache", "asyncRandomCache", "uuidData"}

// kindNanoid is nanoid since 6. It keeps no bytes but the characters it made of
// them, in one text, of which it counts how many are used, and how many it takes
// next: 16 times as many, up to mostNanoid.
const (
	kindNanoid = "nanoid 6"
	mostNanoid = 1 << 15
)

// kindSocketIO is base64id, which names the sessions of socket.io. It keeps its
// bytes in an object, with these properties in this order.
const (
	kindSocketIO  = "socket.io"
	socketIOBytes = 4096
	socketIOIDs   = socketIOBytes / 12
)

var socketIOProperties = []string{"sequenceNumber", "bytesBufferIndex", "isGeneratingBytes", "bytesBuffer"}

// ofPool is whether a word may be the length of a pool.
func ofPool(v uint64) bool { return v&31 == 0 && v >= 32 && v <= mostPool }

// plain is a variable's name without what a bundler adds to tell it from others.
func plain(name string) string { return strings.TrimRight(name, "$_0123456789") }

// pool finds what a library keeps in the array of this length that the variable
// at `at` holds. When it looks like a pool of nobody's that the agent knows it
// answers the variable's name.
func (p *process) pool(at, length uint64) (t target, stranger string) {
	from := p.typedArray(at, length)
	if !p.isRandom(from, length) {
		return
	}
	used := func(slot uint64) (uint64, bool) {
		w, err := p.words(slot, 1)
		return w[0], err == nil && isSmi(w[0], length)
	}
	for _, of := range pools {
		if of.length != 0 && of.length != length {
			continue
		}
		context, variables := p.variables(at, func(name string) bool { return plain(name) == of.bytes })
		// A bundle may have the library twice: then the nearest variable is its own,
		// and of two as near the one that comes after.
		slot, far := uint64(0), uint64(math.MaxUint64)
		for name, other := range variables {
			distance := other - at
			if other < at {
				distance = at - other + 1
			}
			if plain(name) == of.used && distance < far {
				slot, far = other, distance
			}
		}
		if _, ok := used(slot); slot != 0 && ok {
			return target{kind: of.kind, pid: p.pid, at: slot, of: from, state: at, spent: smi(length), context: context + 1, bytes: []span{{from, from + length}}}, ""
		}
	}
	for _, slot := range []uint64{at - 8, at + 8} {
		if n, ok := used(slot); ok && n != 0 && length >= 256 {
			p.variables(at, func(name string) bool { stranger = name; return name != "" })
		}
	}
	if slices.Contains(nodeOwn, stranger) {
		stranger = ""
	}
	return
}

// countsNanoid is whether these may be nanoid's text, how much of it is used and
// how much it takes next.
func countsNanoid(pool, used, next uint64) bool {
	return isTagged(pool) && isSmi(used, mostNanoid) && isSmi(next, mostNanoid) && next>>32%16 == 0 && used <= next && next != 0
}

// nanoid finds the count, by what is next to it. The ids given out may be parts
// of the text, which must stay as it is. So only the count can be written, and
// not under a thread that has it in hand.
func (p *process) nanoid(at uint64) (t target, stranger string) {
	w, err := p.words(at-8, 3)
	if err != nil || !countsNanoid(w[0], w[1], w[2]) {
		return
	}
	text, err := p.words(w[0]-1, 2)
	length := text[1] >> 32
	if err != nil || !isTagged(text[0]) || w[2] != smi(min(16*length, mostNanoid)) || !isSmi(w[1], length) {
		return
	}
	context, variables := p.variables(at-8, func(name string) bool { return plain(name) == "pool" })
	for name, slot := range variables {
		if slot == at && plain(name) == "poolOffset" {
			return target{kind: kindNanoid, pid: p.pid, at: at, of: w[0], state: at, spent: smi(length), context: context + 1}, ""
		}
	}
	p.variables(at-8, func(name string) bool { stranger = name; return name != "" })
	return
}

// socketIO finds base64id's bytes by where its object has how many ids were made
// of them. Before the first ones have come, and when all are used, that is -1.
func (p *process) socketIO(at uint64) (t target, ok bool) {
	w, err := p.words(at-4*8, 7) // map, properties, elements, then its own
	if err != nil || !isTagged(w[0]) || !isSmi(w[3], math.MaxUint32) || !isTagged(w[5]) {
		return
	}
	t = target{kind: kindSocketIO, pid: p.pid, at: at, of: at, state: at, spent: w[4], context: at - 4*8 + 1, filling: at + 8}
	switch {
	case w[4] == smi(math.MaxUint32):
		if !p.isTrue(t.filling) {
			return
		}
	case isSmi(w[4], socketIOIDs):
		from := p.typedArray(at+2*8, socketIOBytes)
		if !p.isRandom(from, socketIOBytes) {
			return
		}
		t.of, t.spent, t.bytes = from, smi(socketIOIDs), []span{{from, from + socketIOBytes}}
	default:
		return
	}
	return t, p.hasProperties(w[0]-1, socketIOProperties)
}

// again finds a cache of Node's or of a library's where it was found before.
func (p *process) again(t target) (found []target) {
	switch t.kind {
	case kindUUID, kindInt:
		if found, err := p.nodeCaches(t.state); err == nil {
			return found
		}
	case kindSocketIO:
		if found, ok := p.socketIO(t.state); ok {
			return []target{found}
		}
	case kindNanoid:
		found, _ := p.nanoid(t.state)
		return []target{found}
	default:
		if len(t.bytes) == 1 {
			found, _ := p.pool(t.state, t.bytes[0].to-t.bytes[0].from)
			return []target{found}
		}
	}
	return nil
}

// hasProperties is whether a map, which describes objects of one shape, says that
// they have these properties first. It points to a list of them, which after a
// head has for each its name and two words more.
func (p *process) hasProperties(shape uint64, names []string) bool {
	parts, _ := p.words(shape, 9)
	for _, part := range parts[1:] {
		if !isTagged(part) {
			continue
		}
		list, _ := p.words(part-1, 5+3*len(names))
	first:
		for first := 2; first <= 5; first++ {
			for i, name := range names {
				if at := list[first+3*i]; !isTagged(at) || p.text(at-1) != name {
					continue first
				}
			}
			return true
		}
	}
	return false
}
