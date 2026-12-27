package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// HevcFrameFlags bitfield in byte 0 of our 16-byte WebSocket HEVC packet header.
const (
	HevcFlagKeyFrame  uint8 = 1 << 0
	HevcFlagMain60FPS uint8 = 1 << 1
	HevcFlagParamSets uint8 = 1 << 2
)

// HevcPacket holds one framed HEVC Annex-B access unit ready for zero-copy WS broadcast.
type HevcPacket struct {
	Wire  []byte // 16-byte LE header + raw Annex-B NALUs
	NAL   []byte // subslice of Wire[16:]
	Seq   uint64
	PtsUS uint64
	W, H  int
	IsKey bool
	Is60  bool
}

// BuildHevcPacket builds a 16-byte little-endian header + raw Annex-B payload packet.
// Header layout:
//
//	[0]     flags (bit0=keyframe, bit1=main_60fps, bit2=has_param_sets)
//	[1]     version (1)
//	[2:4]   width (u16 LE)
//	[4:6]   height (u16 LE)
//	[6:8]   reserved (0)
//	[8:16]  pts_us (u64 LE)
func BuildHevcPacket(nal []byte, seq, ptsUS uint64, w, h int, isKey, is60, hasParams bool) *HevcPacket {
	wire := make([]byte, 16+len(nal))
	var flags uint8
	if isKey {
		flags |= HevcFlagKeyFrame
	}
	if is60 {
		flags |= HevcFlagMain60FPS
	}
	if hasParams {
		flags |= HevcFlagParamSets
	}
	wire[0] = flags
	wire[1] = 1
	binary.LittleEndian.PutUint16(wire[2:4], uint16(w))
	binary.LittleEndian.PutUint16(wire[4:6], uint16(h))
	binary.LittleEndian.PutUint64(wire[8:16], ptsUS)
	copy(wire[16:], nal)
	return &HevcPacket{
		Wire:  wire,
		NAL:   wire[16:],
		Seq:   seq,
		PtsUS: ptsUS,
		W:     w,
		H:     h,
		IsKey: isKey,
		Is60:  is60,
	}
}

type wsClient struct {
	ch      chan *HevcPacket
	needKey bool
}

// HevcHub fans out raw HEVC Annex-B frames to WebCodecs WebSocket viewers with
// zero-latency drop-to-next-keyframe backpressure and instant keyframe priming.
type HevcHub struct {
	mu      sync.Mutex
	clients map[*wsClient]struct{}
	lastKey *HevcPacket

	seq     uint64
	width   int
	height  int
	fps     float64
	kbps    float64
	winT    time.Time
	winF    int
	winB    int
	viewers int32
}

func NewHevcHub() *HevcHub {
	return &HevcHub{
		clients: make(map[*wsClient]struct{}),
		winT:    time.Now(),
	}
}

func (h *HevcHub) Viewers() int32 {
	return atomic.LoadInt32(&h.viewers)
}

func (h *HevcHub) LastKey() *HevcPacket {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastKey
}

func (h *HevcHub) ClearLastKey() {
	h.mu.Lock()
	h.lastKey = nil
	for c := range h.clients {
		c.needKey = true
		for {
			select {
			case <-c.ch:
			default:
				goto drained
			}
		}
	drained:
	}
	h.mu.Unlock()
}

func (h *HevcHub) Stats() (w, hh int, seq uint64, fps, kbps float64, viewers int32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.width, h.height, h.seq, h.fps, h.kbps, atomic.LoadInt32(&h.viewers)
}

func (h *HevcHub) Publish(pkt *HevcPacket) {
	now := time.Now()
	h.mu.Lock()
	h.seq = pkt.Seq
	h.width = pkt.W
	h.height = pkt.H
	h.winF++
	h.winB += len(pkt.NAL)
	if dt := now.Sub(h.winT).Seconds(); dt >= 1.0 {
		if dt > 5.0 {
			h.winT = now
			h.winF = 1
			h.winB = len(pkt.NAL)
		} else {
			h.fps = roundN(float64(h.winF)/dt, 1)
			h.kbps = roundN(float64(h.winB)*8.0/(dt*1000.0), 1)
			h.winT = now
			h.winF = 0
			h.winB = 0
		}
	}
	if pkt.IsKey {
		h.lastKey = pkt
	}
	for c := range h.clients {
		if c.needKey && !pkt.IsKey {
			continue
		}
		select {
		case c.ch <- pkt:
			if pkt.IsKey {
				c.needKey = false
			}
		default:
			// Client fell behind: flush queued stale frames and resync on keyframe
			for {
				select {
				case <-c.ch:
				default:
					goto drained
				}
			}
		drained:
			if pkt.IsKey {
				select {
				case c.ch <- pkt:
					c.needKey = false
				default:
					c.needKey = true
				}
			} else {
				c.needKey = true
			}
		}
	}
	h.mu.Unlock()
}

func (h *HevcHub) subscribe() *wsClient {
	c := &wsClient{
		ch:      make(chan *HevcPacket, 6),
		needKey: true,
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	if h.lastKey != nil {
		c.ch <- h.lastKey
		c.needKey = false
	}
	h.mu.Unlock()
	atomic.AddInt32(&h.viewers, 1)
	return c
}

func (h *HevcHub) unsubscribe(c *wsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	atomic.AddInt32(&h.viewers, -1)
}

func computeWSAccept(key string) string {
	sum := sha1.Sum([]byte(strings.TrimSpace(key) + wsGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func writeWSFrame(w io.Writer, opcode byte, payload []byte) error {
	var hdr [10]byte
	hdr[0] = 0x80 | (opcode & 0x0f) // FIN=1
	n := len(payload)
	hlen := 2
	switch {
	case n < 126:
		hdr[1] = byte(n)
	case n <= 0xffff:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hlen = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hlen = 10
	}
	if _, err := w.Write(hdr[:hlen]); err != nil {
		return err
	}
	if n > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// upgradeWebSocket performs a zero-dependency RFC 6455 HTTP/1.1 WebSocket upgrade.
func upgradeWebSocket(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.ReadWriter, error) {
	if !isSameOriginRequest(r) {
		http.Error(w, "cross-origin websocket forbidden", http.StatusForbidden)
		return nil, nil, fmt.Errorf("cross-origin websocket rejected")
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "websocket upgrade required", http.StatusUpgradeRequired)
		return nil, nil, fmt.Errorf("missing Upgrade: websocket")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		http.Error(w, "missing Sec-WebSocket-Key", http.StatusBadRequest)
		return nil, nil, fmt.Errorf("missing Sec-WebSocket-Key")
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
		return nil, nil, fmt.Errorf("http.Hijacker unsupported")
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, nil, err
	}
	accept := computeWSAccept(key)
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := rw.WriteString(resp); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return conn, rw, nil
}

// ServeWS streams raw HEVC Annex-B packets as binary WebSocket frames.
func (h *HevcHub) ServeWS(w http.ResponseWriter, r *http.Request) {
	conn, rw, err := upgradeWebSocket(w, r)
	if err != nil {
		return
	}
	defer conn.Close()

	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}

	client := h.subscribe()
	defer h.unsubscribe(client)

	var writeMu sync.Mutex
	sendFrame := func(op byte, data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		return writeWSFrame(conn, op, data)
	}

	done := make(chan struct{})
	// Reader loop: handle client close & ping frames so disconnects are detected immediately
	go func() {
		defer close(done)
		br := rw.Reader
		var h2 [2]byte
		var ext [8]byte
		var mask [4]byte
		for {
			if _, err := io.ReadFull(br, h2[:]); err != nil {
				return
			}
			op := h2[0] & 0x0f
			masked := (h2[1] & 0x80) != 0
			plen := uint64(h2[1] & 0x7f)
			switch plen {
			case 126:
				if _, err := io.ReadFull(br, ext[:2]); err != nil {
					return
				}
				plen = uint64(binary.BigEndian.Uint16(ext[:2]))
			case 127:
				if _, err := io.ReadFull(br, ext[:8]); err != nil {
					return
				}
				plen = binary.BigEndian.Uint64(ext[:8])
			}
			if plen > 65536 {
				return
			}
			if masked {
				if _, err := io.ReadFull(br, mask[:]); err != nil {
					return
				}
			}
			var body []byte
			if plen > 0 {
				body = make([]byte, plen)
				if _, err := io.ReadFull(br, body); err != nil {
					return
				}
				if masked {
					for i := range body {
						body[i] ^= mask[i%4]
					}
				}
			}
			switch op {
			case 0x8: // close
				_ = sendFrame(0x8, nil)
				return
			case 0x9: // ping -> pong
				if err := sendFrame(0xA, body); err != nil {
					return
				}
			}
		}
	}()

	pingTick := time.NewTicker(15 * time.Second)
	defer pingTick.Stop()

	for {
		select {
		case <-done:
			return
		case <-pingTick.C:
			if err := sendFrame(0x9, nil); err != nil {
				return
			}
		case pkt := <-client.ch:
			if err := sendFrame(0x2, pkt.Wire); err != nil {
				return
			}
		}
	}
}
