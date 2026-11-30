package core

import (
	"bytes"
	"hash/maphash"
	"math"
)

// StateID is the dense index of an admitted state, in admission order.
type StateID uint32

// NoParent is the parent of an initial state.
const NoParent StateID = math.MaxUint32

// MaxStoreLen is the largest number of states a Store can hold.
const MaxStoreLen = math.MaxUint32

// Arena chunk sizes: the first chunk is small so that tiny runs stay cheap,
// and each new chunk doubles up to maxChunk. A key longer than the next
// chunk gets a chunk of exactly its length.
const (
	minChunk = 256
	maxChunk = 1 << 20
)

// Store is the visited set (D-003): exact lookup by canonical key, plus
// parent, edge ordinal, and depth for each admitted state.
//
// Keys are copied into an append-only arena of byte chunks, and found
// through an open-addressing table with linear probing. Each table slot is
// 0 (empty) or tag<<32 | (id+1), where tag is the high 32 bits of the key's
// hash, and a key's probe starts at tag & mask, so growing the table needs
// only the stored tags, not the keys. A tag match is only a candidate:
// identity is decided by comparing the stored key bytes with the key, in
// full. The table holds no pointers.
type Store struct {
	seed  maphash.Seed
	hash  func([]byte) uint64 // tests only: replaces maphash to force collisions
	table []uint64            // len is a power of two, or 0 before the first Add
	mask  uint64

	chunks [][]byte // the arena; only the last chunk has spare capacity
	ref    []uint64 // key of id: chunk index << 32 | offset in the chunk
	klen   []uint32 // key of id: length

	parent []StateID
	edge   []uint32
	depth  []uint32
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{seed: maphash.MakeSeed()}
}

// Len returns the number of admitted states.
func (s *Store) Len() int { return len(s.klen) }

func (s *Store) sum(key []byte) uint64 {
	if s.hash != nil {
		return s.hash(key)
	}
	return maphash.Bytes(s.seed, key)
}

// key returns the stored key of id, aliasing the arena.
func (s *Store) key(id StateID) []byte {
	r := s.ref[id]
	off := uint32(r)
	return s.chunks[r>>32][off : off+s.klen[id] : off+s.klen[id]]
}

// Lookup returns the ID of the state with the given key, if admitted.
func (s *Store) Lookup(key []byte) (StateID, bool) {
	if len(s.table) == 0 {
		return 0, false
	}
	tag := s.sum(key) >> 32
	for i := tag & s.mask; ; i = (i + 1) & s.mask {
		e := s.table[i]
		if e == 0 {
			return 0, false
		}
		if e>>32 == tag {
			id := StateID(uint32(e) - 1)
			if bytes.Equal(s.key(id), key) {
				return id, true
			}
		}
	}
}

// Add admits a state with the given key and returns its ID. The caller must
// check Lookup first and must not exceed MaxStoreLen.
func (s *Store) Add(key []byte, parent StateID, edge, depth uint32) StateID {
	id := StateID(len(s.klen))
	if 4*(uint64(id)+1) > 3*uint64(len(s.table)) {
		s.grow()
	}
	s.ref = append(s.ref, s.copyKey(key))
	s.klen = append(s.klen, uint32(len(key)))
	tag := s.sum(key) >> 32
	i := tag & s.mask
	for s.table[i] != 0 {
		i = (i + 1) & s.mask
	}
	s.table[i] = tag<<32 | (uint64(id) + 1)
	s.parent = append(s.parent, parent)
	s.edge = append(s.edge, edge)
	s.depth = append(s.depth, depth)
	return id
}

// copyKey appends key to the arena and returns its reference.
func (s *Store) copyKey(key []byte) uint64 {
	if uint64(len(key)) > math.MaxUint32 {
		panic("core: key longer than 4 GiB") // its length would not fit klen
	}
	n := len(s.chunks)
	if n == 0 || cap(s.chunks[n-1])-len(s.chunks[n-1]) < len(key) {
		size := minChunk
		if n > 0 {
			size = min(2*cap(s.chunks[n-1]), maxChunk)
		}
		s.chunks = append(s.chunks, make([]byte, 0, max(size, len(key))))
		n++
	}
	c := s.chunks[n-1]
	off := len(c)
	s.chunks[n-1] = append(c, key...)
	return uint64(n-1)<<32 | uint64(off)
}

// grow doubles the table (or creates it) and reinserts every slot at its
// tag's position, as Add would place it.
func (s *Store) grow() {
	old := s.table
	size := max(2*len(old), 16)
	s.table, s.mask = make([]uint64, size), uint64(size-1)
	for _, e := range old {
		if e == 0 {
			continue
		}
		i := e >> 32 & s.mask
		for s.table[i] != 0 {
			i = (i + 1) & s.mask
		}
		s.table[i] = e
	}
}

// Key returns the canonical key of id.
func (s *Store) Key(id StateID) string { return string(s.key(id)) }

// Parent returns the parent of id, or NoParent for an initial state.
func (s *Store) Parent(id StateID) StateID { return s.parent[id] }

// Edge returns the ordinal of the emission that admitted id, within its
// parent's Next call (or within Init for an initial state).
func (s *Store) Edge(id StateID) uint32 { return s.edge[id] }

// Depth returns the BFS depth of id.
func (s *Store) Depth(id StateID) uint32 { return s.depth[id] }
