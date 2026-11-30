package core

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"testing"
)

// refStore is the baseline visited set (map[string]StateID plus parallel
// slices), kept as the oracle for Store.
type refStore struct {
	ids         map[string]StateID
	keys        []string
	parent      []StateID
	edge, depth []uint32
}

func (r *refStore) add(key []byte, parent StateID, edge, depth uint32) StateID {
	id := StateID(len(r.keys))
	r.ids[string(key)] = id
	r.keys = append(r.keys, string(key))
	r.parent, r.edge, r.depth = append(r.parent, parent), append(r.edge, edge), append(r.depth, depth)
	return id
}

// hashes force collisions: every key in one bucket, tags equal with indexes
// apart, indexes equal with tags apart, and the real hash.
var hashes = map[string]func([]byte) uint64{
	"constant":  func([]byte) uint64 { return 0x1234_5678_0000_0007 },
	"same tag":  func(k []byte) uint64 { return 0xdead_beef<<32 | uint64(len(k)) },
	"low bits":  func(k []byte) uint64 { return uint64(len(k)&7)<<32 | uint64(len(k)) },
	"real hash": nil,
}

// keyStreams returns named key sequences with duplicates, the empty key,
// keys that are prefixes of each other, and keys longer than a chunk.
func keyStreams() map[string][][]byte {
	r := rand.New(rand.NewPCG(1, 2))
	random := make([][]byte, 5000)
	for i := range random {
		k := make([]byte, r.IntN(12))
		for j := range k {
			k[j] = byte(r.IntN(3)) // a small alphabet makes repeats and prefixes common
		}
		random[i] = k
	}
	counters := make([][]byte, 3000)
	for i := range counters {
		counters[i] = binary.AppendUvarint(nil, uint64(i%2000))
	}
	var big [][]byte
	for i, n := range []int{0, minChunk - 1, minChunk, minChunk + 1, 3 * maxChunk / 2, maxChunk, 7, 2*maxChunk + 3, 0, 7} {
		big = append(big, bytes.Repeat([]byte{byte(i % 4)}, n))
	}
	return map[string][][]byte{"random": random, "counters": counters, "big": big}
}

// TestStoreMatchesBaseline feeds the same key streams, through the engine's
// Lookup-then-Add protocol, to Store and to the baseline, under each forced
// hash. Every Lookup result, ID, stored key, and metadata value must agree,
// including after every table growth.
func TestStoreMatchesBaseline(t *testing.T) {
	for hname, h := range hashes {
		for sname, keys := range keyStreams() {
			if hname == "constant" && sname == "random" {
				keys = keys[:1500] // every probe scans the whole cluster
			}
			t.Run(hname+"/"+sname, func(t *testing.T) {
				s, ref := NewStore(), &refStore{ids: map[string]StateID{}}
				s.hash = h
				for i, k := range keys {
					buf := append([]byte(nil), k...)
					got, gotOK := s.Lookup(buf)
					want, wantOK := ref.ids[string(k)]
					if got != want || gotOK != wantOK {
						t.Fatalf("key %d %x: Lookup = %d %v, want %d %v", i, k, got, gotOK, want, wantOK)
					}
					if !wantOK {
						p := NoParent
						if i > 0 {
							p = StateID(uint32(i) % uint32(len(ref.keys)))
						}
						id := s.Add(buf, p, uint32(i), uint32(i/7))
						if wantID := ref.add(k, p, uint32(i), uint32(i/7)); id != wantID {
							t.Fatalf("key %d: Add = %d, want %d", i, id, wantID)
						}
						clear(buf) // the store must have copied the key
					}
				}
				if s.Len() != len(ref.keys) {
					t.Fatalf("Len = %d, want %d", s.Len(), len(ref.keys))
				}
				for id := range StateID(len(ref.keys)) {
					if s.Key(id) != ref.keys[id] || s.Parent(id) != ref.parent[id] ||
						s.Edge(id) != ref.edge[id] || s.Depth(id) != ref.depth[id] {
						t.Fatalf("id %d: stored state differs from the baseline", id)
					}
					if got, ok := s.Lookup([]byte(ref.keys[id])); !ok || got != id {
						t.Fatalf("id %d: final Lookup = %d %v", id, got, ok)
					}
				}
				for _, absent := range [][]byte{[]byte("absent"), {3, 3, 3}, bytes.Repeat([]byte{9}, 40)} {
					if _, ok := s.Lookup(absent); ok {
						t.Fatalf("found a key never added: %x", absent)
					}
				}
			})
		}
	}
}

// TestStoreTableStaysWithinLoad checks the growth rule on a long run: the
// table is a power of two, at most 3/4 full, and every ID is in it once.
func TestStoreTableStaysWithinLoad(t *testing.T) {
	s := NewStore()
	for i := range 100_000 {
		s.Add([]byte(fmt.Sprint(i)), NoParent, 0, 0)
		if n := len(s.table); n&(n-1) != 0 || 4*s.Len() > 3*n {
			t.Fatalf("after %d adds: table size %d", i+1, n)
		}
	}
	seen := make([]bool, s.Len())
	for _, e := range s.table {
		if e != 0 {
			id := uint32(e) - 1
			if seen[id] {
				t.Fatalf("id %d in the table twice", id)
			}
			seen[id] = true
		}
	}
	for id, ok := range seen {
		if !ok {
			t.Fatalf("id %d missing from the table", id)
		}
	}
}
