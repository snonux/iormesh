package claims

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The bpf(2) calls a claim check makes, raw rather than through libbpfgo:
// libbpfgo's GetMapFDByID opens a map read-write, and nothing here may
// write another session's map. All of them are in v5.14
// (kernel/bpf/syscall.c): BPF_MAP_GET_NEXT_ID and BPF_MAP_GET_FD_BY_ID need
// CAP_SYS_ADMIN, the latter takes BPF_F_RDONLY in open_flags, and the fds
// it makes are close-on-exec.

// MapInfo is what a claim check reads of a map: the start of v5.14's
// struct bpf_map_info, whose fields up to btf_value_type_id it has.
type MapInfo struct {
	Type, ID, KeySize, ValueSize, MaxEntries, MapFlags uint32
	Name                                               [16]byte
	IfIndex, BTFVmlinuxValueTypeID                     uint32
	NetnsDev, NetnsIno                                 uint64
	BTFID, BTFKeyTypeID, BTFValueTypeID                uint32
	_                                                  uint32
}

// MapName is info's name up to its first NUL.
func (i MapInfo) MapName() string {
	n := 0
	for n < len(i.Name) && i.Name[n] != 0 {
		n++
	}
	return string(i.Name[:n])
}

// bpfCall runs bpf(2) cmd on attr, a pointer to an attribute struct of
// size bytes.
func bpfCall(cmd int, attr unsafe.Pointer, size uintptr) (int, error) {
	r, _, errno := unix.Syscall(unix.SYS_BPF, uintptr(cmd), uintptr(attr), size)
	if errno != 0 {
		return -1, errno
	}
	return int(r), nil
}

// nextMapID is the id of the host's first map after id, ok false past the
// last.
func nextMapID(id uint32) (next uint32, ok bool, err error) {
	attr := struct{ start, next, flags uint32 }{start: id}
	_, err = bpfCall(unix.BPF_MAP_GET_NEXT_ID, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	if errors.Is(err, unix.ENOENT) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("claims: next map id after %d: %w", id, err)
	}
	return attr.next, true, nil
}

// MapIDs lists the ids of every map on the host.
func MapIDs() ([]uint32, error) {
	var ids []uint32
	for id := uint32(0); ; {
		next, ok, err := nextMapID(id)
		if err != nil || !ok {
			return ids, err
		}
		ids = append(ids, next)
		id = next
	}
}

// openMapRO opens map id read-only.
func openMapRO(id uint32) (int, error) {
	attr := struct{ id, next, flags uint32 }{id: id, flags: unix.BPF_F_RDONLY}
	fd, err := bpfCall(unix.BPF_MAP_GET_FD_BY_ID, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	if err != nil {
		return -1, fmt.Errorf("claims: open map %d: %w", id, err)
	}
	return fd, nil
}

// mapInfoOf reads the map info of fd.
func mapInfoOf(fd int) (MapInfo, error) {
	info := new(MapInfo)
	attr := struct {
		fd, size uint32
		info     uint64
	}{fd: uint32(fd), size: uint32(unsafe.Sizeof(*info)), info: uint64(uintptr(unsafe.Pointer(info)))}
	_, err := bpfCall(unix.BPF_OBJ_GET_INFO_BY_FD, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(info)
	if err != nil {
		return MapInfo{}, fmt.Errorf("claims: map info of fd %d: %w", fd, err)
	}
	return *info, nil
}

// lookupU32 reads the value of key in map fd into value, which must be the
// map's value size; ok false if there is none.
func lookupU32(fd int, key uint32, value []byte) (ok bool, err error) {
	k := make([]byte, 4)
	*(*uint32)(unsafe.Pointer(&k[0])) = key
	attr := struct {
		fd, _      uint32
		key, value uint64
		flags      uint64
	}{fd: uint32(fd), key: uint64(uintptr(unsafe.Pointer(&k[0]))),
		value: uint64(uintptr(unsafe.Pointer(&value[0])))}
	_, err = bpfCall(unix.BPF_MAP_LOOKUP_ELEM, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(k)
	runtime.KeepAlive(value)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claims: look up %d: %w", key, err)
	}
	return true, nil
}

// ReadInfo reads the info of map id.
func ReadInfo(id uint32) (MapInfo, error) {
	m, err := openKernelMap(id)
	if err != nil {
		return MapInfo{}, err
	}
	defer func() { _ = m.Close() }()
	return m.info, nil
}

// kernelMap is a map opened read-only by id.
type kernelMap struct {
	fd   int
	info MapInfo
}

// openKernelMap opens map id read-only and reads its info.
func openKernelMap(id uint32) (*kernelMap, error) {
	fd, err := openMapRO(id)
	if err != nil {
		return nil, err
	}
	info, err := mapInfoOf(fd)
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return &kernelMap{fd: fd, info: info}, nil
}

func (m *kernelMap) Info() MapInfo { return m.info }

func (m *kernelMap) FD() int { return m.fd }

func (m *kernelMap) Lookup(key uint32) ([]byte, bool, error) {
	if m.info.ValueSize == 0 {
		return nil, false, errors.New("claims: map without a value")
	}
	v := make([]byte, m.info.ValueSize)
	ok, err := lookupU32(m.fd, key, v)
	return v, ok, err
}

func (m *kernelMap) Close() error { return unix.Close(m.fd) }
