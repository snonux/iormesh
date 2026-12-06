package bpf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/types"
)

// The followed processes' map, its counter of refused children and its
// load-time switch (maps.h, flags.h; decision #48).
const (
	followMapName        = "follow_map"
	followRefusedMapName = "follow_refused_map"
	followFlagName       = "IORMESH_FOLLOWED"
)

// DefaultFollowed is follow_map's size as maps.h has it, the most followed
// processes a session traces, their children included.
const DefaultFollowed = 8192

// ErrFollowedFull: as many processes are followed as follow_map has room
// for. They stay traced, and the targets have their own room.
var ErrFollowedFull = errors.New("as many processes are followed as the kernel's follow_map has room for")

// setFollowed sets the load-time switch and follow_map's size, n. It is
// preallocated, so a session that follows nothing (0) shrinks it to one
// entry, which it never uses.
func (t *Tracer) setFollowed(n uint32) error {
	t.follows = n > 0
	flag := uint32(0)
	if t.follows {
		flag = 1
	}
	if err := t.module.InitGlobalVariable(followFlagName, flag); err != nil {
		return fmt.Errorf("set %s: %w", followFlagName, err)
	}
	if n == DefaultFollowed {
		return nil
	}
	m, err := t.module.GetMap(followMapName)
	if err != nil {
		return fmt.Errorf("get %s: %w", followMapName, err)
	}
	if err := m.SetMaxEntries(max(n, 1)); err != nil {
		return fmt.Errorf("resize %s: %w", followMapName, err)
	}
	return nil
}

// errNotFollowing: the tracer was opened without Config.Followed.
var errNotFollowing = errors.New("bpf: the tracer follows no processes")

// AddFollowed traces pid, a local peer of a traced process (decision #45),
// and its children as followed processes. It replaces no entry: added is
// false when pid has one already. Either the kernel added it and its fork
// record is still on its way, or, in a pattern session, its exec awaits its
// verdict; the caller asks again once those records were handled. So a
// process is taken on once. No room is ErrFollowedFull. pid's target hint
// bit is set first (setHint), and again after the insert, as AddTarget's.
//
// Like AddTarget, it writes a bare TRACED(0) word by a map update from
// userspace, which has no bound (decision #51): only the root tests call
// it, for a process they started themselves. A session follows a peer with
// TakeOn (followPeer), which the kernel checks.
func (t *Tracer) AddFollowed(pid uint32) (added bool, err error) {
	m, f, err := t.entryMaps()
	switch {
	case err != nil:
		return false, err
	case f == nil:
		return false, errNotFollowing
	}
	if err := t.setHint(pid); err != nil {
		return false, err
	}
	added, err = addFollowed(m, f, pid)
	return added, errors.Join(err, t.setHint(pid))
}

// followedValue is one follow_map value, struct iormesh_followed (maps.h):
// the word, and the link to the creator that only the fork hook writes
// (decision #52). The Word comes first, so a reader of the word alone reads
// its first 8 bytes.
type followedValue struct {
	Word, LinkBound, CreatorStart uint64
	CreatorPid, Pad               uint32
}

// addFollowed is AddFollowed on target_map m and follow_map f. target_map
// is read again after the insert, as the kernel may have added an entry
// there since the first time. Then the new entry is taken back, as
// target_map's decides. One the kernel adds later also decides. The entry
// has no link: userspace names no creator.
func addFollowed(m, f targetStore, pid uint32) (bool, error) {
	if _, ok, err := lookupTarget(m, pid); ok || err != nil {
		return false, err
	}
	traced := followedValue{Word: word(stateTraced, 0)}
	err := f.UpdateValueFlags(unsafe.Pointer(&pid), unsafe.Pointer(&traced), bpf.MapFlagUpdateNoExist)
	switch {
	case errors.Is(err, syscall.EEXIST):
		return false, nil
	case errors.Is(err, syscall.E2BIG):
		return false, fmt.Errorf("follow %d: %w", pid, ErrFollowedFull)
	case err != nil:
		return false, fmt.Errorf("follow %d: %w", pid, err)
	}
	if _, ok, err := lookupTarget(m, pid); ok || err != nil {
		return false, errors.Join(err, deleteEntry(f, pid))
	}
	return true, nil
}

// hasEntry reports whether pid is in m. m may be nil (entryMaps).
func hasEntry(m targetStore, pid uint32) (bool, error) {
	if m == nil {
		return false, nil
	}
	_, err := m.GetValue(unsafe.Pointer(&pid))
	if err != nil && !errors.Is(err, syscall.ENOENT) {
		return false, fmt.Errorf("look up the entry of %d: %w", pid, err)
	}
	return err == nil, nil
}

// deleteEntry removes pid from m, if it is there. m may be nil (entryMaps).
func deleteEntry(m targetStore, pid uint32) error {
	if m == nil {
		return nil
	}
	if err := m.DeleteKey(unsafe.Pointer(&pid)); err != nil && !errors.Is(err, syscall.ENOENT) {
		return fmt.Errorf("remove the entry of %d: %w", pid, err)
	}
	return nil
}

// EntryClass is the class of pid's entry right now, read as the kernel
// reads it (iormesh_entry_class): types.ClassTarget, types.ClassFollowed,
// or types.ClassUnknown if it has none that is traced. For tests and
// diagnostics: the kernel changes entries by itself (Targeted).
func (t *Tracer) EntryClass(pid uint32) (types.Class, error) {
	m, f, err := t.entryMaps()
	if err != nil {
		return types.ClassUnknown, err
	}
	v, ok, err := lookupTarget(m, pid)
	switch {
	case err != nil:
		return types.ClassUnknown, err
	case ok && v.State() == stateTraced:
		return types.ClassTarget, nil
	case f == nil:
		return types.ClassUnknown, nil
	}
	switch w, followed, err := lookupFollowed(f, pid); {
	case err != nil:
		return types.ClassUnknown, err
	case followed && w>>62 == stateTraced:
		return types.ClassFollowed, nil
	}
	// It may have moved between the two lookups.
	if v, ok, err = lookupTarget(m, pid); err == nil && ok && v.State() == stateTraced {
		return types.ClassTarget, nil
	}
	return types.ClassUnknown, err
}

// lookupFollowed reads pid's follow_map word, the first 8 bytes of its
// value (followedValue); ok is false when there is none.
func lookupFollowed(f targetStore, pid uint32) (w uint64, ok bool, err error) {
	raw, err := f.GetValue(unsafe.Pointer(&pid))
	switch {
	case errors.Is(err, syscall.ENOENT):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("look up the followed entry of %d: %w", pid, err)
	case len(raw) < 8:
		return 0, false, fmt.Errorf("followed entry of %d bytes, want 8", len(raw))
	}
	return binary.NativeEndian.Uint64(raw), true, nil
}

// readRefused returns follow_refused_map's count, or 0 for a tracer that
// follows nothing.
func (t *Tracer) readRefused() (uint64, error) {
	if !t.follows {
		return 0, nil
	}
	m, err := t.module.GetMap(followRefusedMapName)
	if err != nil {
		return 0, fmt.Errorf("get %s: %w", followRefusedMapName, err)
	}
	n, err := readKernelDrops(m)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", followRefusedMapName, err)
	}
	return n, nil
}
