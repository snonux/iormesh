package bpf

import (
	"fmt"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"
)

// Config.TestFullOwnerMap (task 3s4): sock_owner_map (internal/c/sock.c)
// is an LRU hash, which evicts rather than fills, so a failed owner update
// cannot be brought about on a real session. The test swaps it for a plain
// hash of one entry before the load and fills that entry with a key no
// socket has, so every later registration of a new socket fails (E2BIG):
// the seeding's lost snapshot must then be counted (Losses.Kernel). The
// programs only call the hash helpers on the map, which the verifier takes
// alike for both types.

// fullOwnerKey is the key that fills the shrunken map: no struct sock
// lives at address 1.
const fullOwnerKey = uint64(1)

// shrinkOwnerMap turns sock_owner_map into a plain hash of one entry,
// before the load, if on (Config.TestFullOwnerMap).
func (t *Tracer) shrinkOwnerMap(on bool) error {
	if !on {
		return nil
	}
	m, err := t.module.GetMap(sockOwnerMapName)
	if err != nil {
		return fmt.Errorf("get %s: %w", sockOwnerMapName, err)
	}
	if err := m.SetType(bpf.MapTypeHash); err != nil {
		return fmt.Errorf("retype %s: %w", sockOwnerMapName, err)
	}
	if err := m.SetMaxEntries(1); err != nil {
		return fmt.Errorf("shrink %s: %w", sockOwnerMapName, err)
	}
	return nil
}

// fillOwnerMap takes the shrunken map's one entry, after the load, if on.
func (t *Tracer) fillOwnerMap(on bool) error {
	if !on {
		return nil
	}
	m, err := t.module.GetMap(sockOwnerMapName)
	if err != nil {
		return fmt.Errorf("get %s: %w", sockOwnerMapName, err)
	}
	key := fullOwnerKey
	value := make([]byte, m.ValueSize())
	if err := m.Update(unsafe.Pointer(&key), unsafe.Pointer(&value[0])); err != nil {
		return fmt.Errorf("fill %s: %w", sockOwnerMapName, err)
	}
	return nil
}
