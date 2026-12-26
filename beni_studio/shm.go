package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// ShmRing provides strictly read-only (O_RDONLY, PROT_READ) lock-free access to
// Mondo Beni's /dev/shm/md_bus_v2__* ring buffers. Supports both V26.11
// (format=5, hdr=0x180) and V26.12+ (format=6, hdr stored at offset 0x38, e.g. 0x2c0).
type ShmRing struct {
	Path     string
	fd       int
	data     []byte
	hdrSize  uint64
	cap      uint32
	slotSize uint32
	lastSeq  uint64
}

func OpenShmRing(path string) (*ShmRing, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	if st.Size < 0x180 {
		syscall.Close(fd)
		return nil, fmt.Errorf("ring %s too small: %d", path, st.Size)
	}
	mem, err := syscall.Mmap(fd, 0, int(st.Size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		syscall.Close(fd)
		return nil, err
	}
	capVal := binary.LittleEndian.Uint32(mem[0x10:0x14])
	slotSz := binary.LittleEndian.Uint32(mem[0x14:0x18])
	fmtVer := binary.LittleEndian.Uint32(mem[0x1c:0x20])

	hdrSize := uint64(0x180)
	if fmtVer >= 6 {
		if off := binary.LittleEndian.Uint32(mem[0x38:0x3c]); off >= 0x180 && uint64(off) < uint64(len(mem)) {
			hdrSize = uint64(off)
		} else {
			hdrSize = 0x2c0
		}
	}
	if capVal == 0 || slotSz < 8 || hdrSize+uint64(capVal)*uint64(slotSz) > uint64(len(mem)) {
		syscall.Munmap(mem)
		syscall.Close(fd)
		return nil, fmt.Errorf("invalid ring geometry for %s (cap=%d slot=%d hdr=0x%x size=%d)", path, capVal, slotSz, hdrSize, len(mem))
	}
	r := &ShmRing{
		Path:     path,
		fd:       fd,
		data:     mem,
		hdrSize:  hdrSize,
		cap:      capVal,
		slotSize: slotSz,
	}
	r.lastSeq = r.HeadSeq()
	return r, nil
}

func (r *ShmRing) Close() {
	if r == nil {
		return
	}
	if r.data != nil {
		_ = syscall.Munmap(r.data)
		r.data = nil
	}
	if r.fd >= 0 {
		_ = syscall.Close(r.fd)
		r.fd = -1
	}
}

func (r *ShmRing) HeadSeq() uint64 {
	if r == nil || len(r.data) < 8 {
		return 0
	}
	ptr := (*uint64)(unsafe.Pointer(&r.data[0]))
	return atomic.LoadUint64(ptr)
}

// ReadSeq copies the payload for 1-based sequence seq into dst (resizing if needed)
// and verifies the slot was not overwritten during the copy.
func (r *ShmRing) ReadSeq(seq uint64, dst []byte) ([]byte, bool) {
	if r == nil || len(r.data) == 0 || seq == 0 {
		return nil, false
	}
	headBefore := r.HeadSeq()
	if seq > headBefore || headBefore-seq >= uint64(r.cap) {
		return nil, false
	}
	idx := (seq - 1) % uint64(r.cap)
	slotOff := r.hdrSize + idx*uint64(r.slotSize)
	if slotOff+4 > uint64(len(r.data)) {
		return nil, false
	}
	msgLen := binary.LittleEndian.Uint32(r.data[slotOff : slotOff+4])
	if msgLen == 0 || msgLen > r.slotSize-4 || slotOff+4+uint64(msgLen) > uint64(len(r.data)) {
		return nil, false
	}
	if cap(dst) < int(msgLen) {
		dst = make([]byte, msgLen)
	} else {
		dst = dst[:msgLen]
	}
	copy(dst, r.data[slotOff+4:slotOff+4+uint64(msgLen)])

	headAfter := r.HeadSeq()
	if headAfter-seq >= uint64(r.cap) {
		return nil, false
	}
	return dst, true
}

func (r *ShmRing) ReadLatest(dst []byte) ([]byte, uint64, bool) {
	head := r.HeadSeq()
	if head == 0 {
		return nil, 0, false
	}
	out, ok := r.ReadSeq(head, dst)
	return out, head, ok
}

// PhysMemReader reads physical addresses from /dev/mem strictly O_RDONLY.
type PhysMemReader struct {
	fd     int
	pageSz uint64
}

func OpenPhysMem() (*PhysMemReader, error) {
	fd, err := syscall.Open("/dev/mem", syscall.O_RDONLY|syscall.O_SYNC, 0)
	if err != nil {
		return nil, err
	}
	ps := uint64(os.Getpagesize())
	if ps == 0 {
		ps = 4096
	}
	return &PhysMemReader{fd: fd, pageSz: ps}, nil
}

func (m *PhysMemReader) Close() {
	if m != nil && m.fd >= 0 {
		_ = syscall.Close(m.fd)
		m.fd = -1
	}
}

func (m *PhysMemReader) Read(physAddr uint64, size int, dst []byte) ([]byte, error) {
	if m == nil || m.fd < 0 {
		return nil, fmt.Errorf("/dev/mem unavailable")
	}
	if physAddr == 0 || size <= 0 || size > 4*1024*1024 {
		return nil, fmt.Errorf("invalid phys read 0x%x len=%d", physAddr, size)
	}
	mask := m.pageSz - 1
	aligned := physAddr & ^mask
	off := int(physAddr & mask)
	mapLen := int((uint64(off+size) + mask) & ^mask)

	mem, err := syscall.Mmap(m.fd, int64(aligned), mapLen, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	defer syscall.Munmap(mem)

	if cap(dst) < size {
		dst = make([]byte, size)
	} else {
		dst = dst[:size]
	}
	copy(dst, mem[off:off+size])
	return dst, nil
}

func rdF32(b []byte, off int) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(b[off : off+4]))
}

func rdF64(b []byte, off int) float64 {
	return math.Float64frombits(binary.LittleEndian.Uint64(b[off : off+8]))
}

func roundN(v float64, decimals int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	p := math.Pow10(decimals)
	return math.Round(v*p) / p
}
