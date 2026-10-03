// Package rpmheadertest builds the hostile rpm corpus from the parser
// probes (labelled A-V) in code.
package rpmheadertest

import (
	"bytes"
	"encoding/binary"
)

type entry struct {
	tag, typ uint32
	data     []byte
	count    uint32
	off      int64 // -1: computed
}

func e(tag, typ uint32, data []byte, count uint32) entry { return entry{tag, typ, data, count, -1} }

func strs(ss ...string) []byte {
	var b []byte
	for _, s := range ss {
		b = append(b, s...)
		b = append(b, 0)
	}
	return b
}

func i16(vs ...uint16) []byte {
	b := make([]byte, 2*len(vs))
	for i, v := range vs {
		binary.BigEndian.PutUint16(b[i*2:], v)
	}
	return b
}

func i32(vs ...uint32) []byte {
	b := make([]byte, 4*len(vs))
	for i, v := range vs {
		binary.BigEndian.PutUint32(b[i*4:], v)
	}
	return b
}

func i64(vs ...uint64) []byte {
	b := make([]byte, 8*len(vs))
	for i, v := range vs {
		binary.BigEndian.PutUint64(b[i*8:], v)
	}
	return b
}

// header builds a header blob; non-zero entriesOverride/sizeOverride
// replace the intro's counts.
func header(es []entry, pad bool, entriesOverride, sizeOverride uint32) []byte {
	var store, idx bytes.Buffer
	align := map[uint32]int{3: 2, 4: 4, 5: 8}
	for _, en := range es {
		if a, ok := align[en.typ]; ok {
			for store.Len()%a != 0 {
				store.WriteByte(0)
			}
		}
		off := uint32(store.Len()) //nolint:gosec // tiny test headers
		if en.off >= 0 {
			off = uint32(en.off) //nolint:gosec // deliberately out of range
		}
		_ = binary.Write(&idx, binary.BigEndian, [4]uint32{en.tag, en.typ, off, en.count})
		store.Write(en.data)
	}
	var out bytes.Buffer
	out.Write([]byte{0x8e, 0xad, 0xe8, 1, 0, 0, 0, 0})
	n := uint32(len(es)) //nolint:gosec // tiny test headers
	if entriesOverride != 0 {
		n = entriesOverride
	}
	sz := uint32(store.Len()) //nolint:gosec // tiny test headers
	if sizeOverride != 0 {
		sz = sizeOverride
	}
	_ = binary.Write(&out, binary.BigEndian, n)
	_ = binary.Write(&out, binary.BigEndian, sz)
	out.Write(idx.Bytes())
	out.Write(store.Bytes())
	if pad {
		out.Write(make([]byte, (8-store.Len()%8)%8))
	}
	return out.Bytes()
}

func lead() []byte {
	l := make([]byte, 96)
	copy(l, []byte{0xed, 0xab, 0xee, 0xdb, 3, 0})
	binary.BigEndian.PutUint16(l[78:], 5) // signature type HEADERSIG
	return l
}

func sigHeader() []byte { return header([]entry{e(1000, 4, i32(0), 1)}, true, 0, 0) }

var base = []entry{e(1000, 6, strs("foo"), 1), e(1001, 6, strs("1.0"), 1), e(1002, 6, strs("1"), 1), e(1022, 6, strs("noarch"), 1)}

func pkg(extra []entry) []byte {
	h := header(append(append([]entry{}, base...), extra...), false, 0, 0)
	return append(append(lead(), sigHeader()...), h...)
}

func withMain(main []byte) []byte { return append(append(lead(), sigHeader()...), main...) }

// Valid is a minimal well-formed rpm (foo-1.0-1.noarch, no files).
func Valid() []byte { return pkg(nil) }

// Hostile returns the probe inputs by the parser report's names.
func Hostile() map[string][]byte {
	m := map[string][]byte{}
	// Weak deps: SUPPLEMENT* without SUGGEST*, and unequal counts.
	m["A"] = pkg([]entry{e(5052, 8, strs("langpack-foo"), 1), e(5053, 8, strs(""), 1), e(5054, 4, i32(0), 1)})
	m["A2"] = pkg([]entry{e(5049, 8, strs("s1"), 1), e(5050, 8, strs(""), 1), e(5051, 4, i32(0x2000000), 1),
		e(5052, 8, strs("p1", "p2"), 2), e(5053, 8, strs("", ""), 2), e(5054, 4, i32(0, 0), 2)})
	// LONGFILESIZES only (v6 shape), a 4 GiB file.
	m["B"] = pkg([]entry{e(1116, 4, i32(0), 1), e(1117, 8, strs("big.img"), 1), e(1118, 8, strs("/opt/"), 1),
		e(1030, 3, i16(0x81a4), 1), e(1034, 4, i32(0), 1), e(1037, 4, i32(0), 1),
		e(1039, 8, strs("root"), 1), e(1040, 8, strs("root"), 1), e(1035, 8, strs(""), 1), e(1036, 8, strs(""), 1),
		e(5008, 5, i64(1<<32), 1)})
	// Requires: names=2/flags=1, and names without flags or versions.
	m["C"] = pkg([]entry{e(1049, 8, strs("bar", "baz"), 2), e(1050, 8, strs("", ""), 2), e(1048, 4, i32(0), 1)})
	m["C2"] = pkg([]entry{e(1049, 8, strs("bar"), 1)})
	// Integer counts far beyond the store: 381 MiB / 32 GiB in the old parser.
	m["D"] = pkg([]entry{e(1048, 4, i32(0), 50_000_000)})
	m["D2"] = pkg([]entry{e(1048, 5, i64(0), 0xFFFFFFFF)})
	x := pkg(nil)
	mainOff := 96 + len(sigHeader())
	x[mainOff], x[mainOff+1], x[mainOff+2] = 0, 0, 0
	m["E"] = x // main header magic zeroed
	m["F"] = withMain(header(base, false, 0x0FFFFFFF, 0))
	m["G"] = withMain(header(base, false, 0, 0xFFFFFFF0))
	m["G2"] = withMain(header(base, false, 0, 32<<20))
	m["G3"] = append(lead(), header([]entry{e(1000, 4, i32(0), 1)}, true, 0, 0xFFFFFFF0)...)
	m["H"] = pkg([]entry{{1004, 6, strs("x"), 1, 0x80000000}})
	m["H2"] = pkg([]entry{{1004, 6, strs("x"), 1, 0x7FFFFFF0}})
	m["I"] = pkg([]entry{e(1049, 8, strs("a"), 0x7FFFFFFF)})
	m["K"] = pkg([]entry{e(1049, 8, strs("a"), 0xFFFFFFFF)})
	m["K2"] = pkg([]entry{e(1048, 4, i32(0), 0xFFFFFFFF)})
	// DIRINDEXES out of range.
	m["J"] = pkg([]entry{e(1028, 4, i32(1), 1), e(1030, 3, i16(0x81a4), 1), e(1034, 4, i32(0), 1), e(1035, 8, strs(""), 1),
		e(1036, 8, strs(""), 1), e(1037, 4, i32(0), 1), e(1039, 8, strs("root"), 1), e(1040, 8, strs("root"), 1),
		e(1116, 4, i32(7), 1), e(1117, 8, strs("f"), 1), e(1118, 8, strs("/opt/"), 1)})
	// Two basenames, one of everything else.
	m["P"] = pkg([]entry{e(1028, 4, i32(1), 1), e(1030, 3, i16(0x81a4), 1), e(1034, 4, i32(0), 1), e(1035, 8, strs(""), 1),
		e(1036, 8, strs(""), 1), e(1037, 4, i32(0), 1), e(1039, 8, strs("root"), 1), e(1040, 8, strs("root"), 1),
		e(1116, 4, i32(0, 0), 2), e(1117, 8, strs("f", "g"), 2), e(1118, 8, strs("/opt/"), 1)})
	m["O"] = pkg([]entry{e(1004, 42, strs("x"), 1)})
	q := pkg([]entry{e(1004, 6, strs("a summary that is long enough"), 1)})
	m["Q"] = q[:len(q)-10]
	m["S"] = pkg([]entry{e(1004, 6, strs("a", "b", "c"), 3)})
	m["T"] = withMain(header([]entry{e(1001, 6, strs("1"), 1)}, false, 0, 0))
	m["U"] = withMain(header([]entry{e(1000, 4, i32(5), 1), e(1001, 6, strs("1"), 1), e(1002, 6, strs("1"), 1), e(1022, 6, strs("noarch"), 1)}, false, 0, 0))
	m["V"] = lead()
	return m
}
