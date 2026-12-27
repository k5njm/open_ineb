package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var turboLUT [256][3]uint8

func init() {
	for i := 0; i < 256; i++ {
		x := float64(i) / 255.0
		clamp := func(v float64) uint8 {
			if v < 0 {
				return 0
			}
			if v > 1 {
				return 255
			}
			return uint8(v * 255.0)
		}
		r := 0.1357 + x*(4.6154+x*(-42.6603+x*(132.1311+x*(-152.9424+x*59.2864))))
		g := 0.0914 + x*(2.1942+x*(4.8430+x*(-14.1850+x*(4.2773+x*2.8296))))
		b := 0.1067 + x*(12.6419+x*(-60.5820+x*(110.3628+x*(-89.9031+x*27.3482))))
		turboLUT[i] = [3]uint8{clamp(r), clamp(g), clamp(b)}
	}
}

type FrameHub struct {
	mu      sync.Mutex
	cond    *sync.Cond
	jpeg    []byte
	seq     uint64
	ptsNS   uint64
	width   int
	height  int
	rxCount uint64
	fps     float64
	kbps    float64
	winT        time.Time
	lastUpdated time.Time
	winF        int
	winB    int
	viewers int32
}

func NewFrameHub() *FrameHub {
	h := &FrameHub{winT: time.Now()}
	h.cond = sync.NewCond(&h.mu)
	return h
}

func (h *FrameHub) Update(jpg []byte, seq, ptsNS uint64, w, hh, rawBytes int) {
	now := time.Now()
	h.mu.Lock()
	h.jpeg = jpg
	h.lastUpdated = now
	h.seq = seq
	h.ptsNS = ptsNS
	h.width = w
	h.height = hh
	h.rxCount++
	h.winF++
	h.winB += rawBytes
	if dt := now.Sub(h.winT).Seconds(); dt >= 1.0 {
		if dt > 5.0 {
			h.winT = now
			h.winF = 1
			h.winB = rawBytes
		} else {
			h.fps = roundN(float64(h.winF)/dt, 1)
			h.kbps = roundN(float64(h.winB)*8.0/(dt*1000.0), 1)
			h.winT = now
			h.winF = 0
			h.winB = 0
		}
	}
	h.cond.Broadcast()
	h.mu.Unlock()
}

func (h *FrameHub) Snapshot() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.jpeg
}

func (h *FrameHub) FreshSnapshot(maxAge time.Duration) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.jpeg) == 0 || time.Since(h.lastUpdated) > maxAge {
		return nil
	}
	return h.jpeg
}

func (h *FrameHub) ServeMJPEG(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	atomic.AddInt32(&h.viewers, 1)
	defer atomic.AddInt32(&h.viewers, -1)

	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")

	ctx := r.Context()
	// Wake up blocked waiter if client disconnects
	go func() {
		<-ctx.Done()
		h.mu.Lock()
		h.cond.Broadcast()
		h.mu.Unlock()
	}()

	var lastRx uint64
	for ctx.Err() == nil {
		h.mu.Lock()
		for h.rxCount == lastRx && ctx.Err() == nil {
			h.cond.Wait()
		}
		if ctx.Err() != nil {
			h.mu.Unlock()
			return
		}
		jpg := h.jpeg
		lastRx = h.rxCount
		h.mu.Unlock()
		if len(jpg) == 0 {
			continue
		}
		hdr := fmt.Sprintf("--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(jpg))
		if _, err := io.WriteString(w, hdr); err != nil {
			return
		}
		if _, err := w.Write(jpg); err != nil {
			return
		}
		if _, err := io.WriteString(w, "\r\n"); err != nil {
			return
		}
		flusher.Flush()
	}
}

type LiveEngine struct {
	stereoFPS int
	depthFPS  int
	overlayHz int
	tlsPort   string

	front     *FrameHub
	frontHevc *HevcHub
	left      *FrameHub
	right     *FrameHub
	depth     *FrameHub

	mem *PhysMemReader

	mu          sync.RWMutex
	pmu         *PmuData
	camStatus   *CameraStatus
	control     *ControlStatus
	camIMU      *CameraIMU
	robotPose   *RobotPose
	targets     *TrackingTargets
	keypoints   *PersonKeypoints
	gesture     *TargetGesture
	lastDepth   *DepthFrame
	cpuTempC    float64
	ddrTempC    float64
	syncMs      float64
	blackboxGB  [2]float64 // [used, total]
	internalGB  [2]float64
	deskMode    string
	frontSource string
	updatedAt   map[string]int64
	ringsOK     map[string]bool
	sseClients  int32
	ringGen     int64

	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

func NewLiveEngine(stereoFPS, depthFPS, overlayHz int) *LiveEngine {
	mem, err := OpenPhysMem()
	if err != nil {
		log.Printf("[live] /dev/mem open failed (stereo cameras unavailable): %v", err)
	}
	return &LiveEngine{
		stereoFPS:   stereoFPS,
		depthFPS:    depthFPS,
		overlayHz:   overlayHz,
		front:       NewFrameHub(),
		frontHevc:   NewHevcHub(),
		left:        NewFrameHub(),
		right:       NewFrameHub(),
		depth:       NewFrameHub(),
		mem:         mem,
		frontSource: "idle",
		updatedAt:   make(map[string]int64),
		ringsOK:     make(map[string]bool),
		stopCh:      make(chan struct{}),
	}
}

func (e *LiveEngine) Start() {
	e.wg.Add(5)
	go func() { defer e.wg.Done(); e.runFrontLoop() }()
	go func() { defer e.wg.Done(); e.runStereoLoop("left", "/dev/shm/md_bus_v2__data_percept_image__l", e.left) }()
	go func() { defer e.wg.Done(); e.runStereoLoop("right", "/dev/shm/md_bus_v2__data_percept_image__r", e.right) }()
	go func() { defer e.wg.Done(); e.runDepthLoop() }()
	go func() { defer e.wg.Done(); e.runOverlayAndTelemLoop() }()
}

func (e *LiveEngine) Stop() {
	e.stopOnce.Do(func() {
		close(e.stopCh)
		e.wg.Wait()
		if e.mem != nil {
			e.mem.Close()
		}
	})
}

func (e *LiveEngine) sleep(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-e.stopCh:
		return false
	case <-timer.C:
		return true
	}
}

// ResetRings forces all SHM ring readers to close and reopen /dev/shm/md_bus_v2__*
// on their next poll (e.g. after `desk-mode off` restarts the /md daemon stack).
func (e *LiveEngine) ResetRings() {
	atomic.AddInt64(&e.ringGen, 1)
}

func readDeskModeState() string {
	b, err := os.ReadFile("/run/beni_desk_mode")
	if err != nil {
		return "full"
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "standard"
	}
	return s
}

func tryOpenRing(path string) *ShmRing {
	r, err := OpenShmRing(path)
	if err != nil {
		return nil
	}
	return r
}

func (e *LiveEngine) setRingStatus(name string, ok bool) {
	e.mu.Lock()
	e.ringsOK[name] = ok
	e.mu.Unlock()
}

func (e *LiveEngine) setFrontSource(src string) {
	e.mu.Lock()
	e.frontSource = src
	e.mu.Unlock()
}

// seekLatestKeyframe scans backward from the current ring head ONLY to the most recent
// HEVC IDR/CRA keyframe (never rewinding a full ring of stale backlog).
// Returns seq-1 so the caller's `for ring.lastSeq < head { ring.lastSeq++ ... }` loop
// reads the keyframe first. If no keyframe is currently in the ring, returns head
// so we wait cleanly for the next live frame with zero stale backlog.
func seekLatestKeyframe(ring *ShmRing, parseFn func([]byte) (*FrontH265Meta, bool), buf []byte) (uint64, []byte) {
	head := ring.HeadSeq()
	if head == 0 {
		return 0, buf
	}
	minSeq := uint64(1)
	if head >= uint64(ring.cap) {
		minSeq = head - uint64(ring.cap) + 1
	}
	for seq := head; seq >= minSeq; seq-- {
		p, ok := ring.ReadSeq(seq, buf)
		if !ok {
			if seq == 0 {
				break
			}
			continue
		}
		buf = p
		if fm, ok := parseFn(p); ok && IsHevcKeyFrame(fm.NAL) {
			return seq - 1, buf
		}
		if seq == minSeq {
			break
		}
	}
	return head, buf
}

// mjpegTranscoder runs a single-threaded low-latency /md/bin/ffmpeg HEVC->MJPEG subprocess
// on demand ONLY when MJPEG viewers are connected. WebCodecs WS viewers never spawn ffmpeg.
type mjpegTranscoder struct {
	hub        *FrameHub
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	feedCh     chan *HevcPacket
	done       chan struct{}
	writerDone chan struct{}
	stopCh     chan struct{}
	stopOne    sync.Once

	metaMu  sync.Mutex
	curSeq  uint64
	curPts  uint64
	curW    int
	curH    int
	curRaw  int
	needKey bool
}

func startMjpegTranscoder(hub *FrameHub, initialKey *HevcPacket) (*mjpegTranscoder, error) {
	ffBin := "/md/bin/ffmpeg"
	if _, err := os.Stat(ffBin); err != nil {
		ffBin = "ffmpeg"
	}
	// -threads 1 -thread_type slice eliminates ~1.0s libavcodec multi-thread frame reorder buffering
	cmd := exec.Command(
		ffBin,
		"-hide_banner", "-loglevel", "error",
		"-fflags", "nobuffer+discardcorrupt",
		"-flags", "low_delay",
		"-threads", "1", "-thread_type", "slice",
		"-probesize", "32768", "-analyzeduration", "0",
		"-f", "hevc", "-i", "pipe:0",
		"-an", "-f", "image2pipe", "-vcodec", "mjpeg", "-q:v", "6", "pipe:1",
	)
	cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH=/md/lib:/usr/hobot/lib")
	return startMjpegTranscoderCmd(hub, cmd, initialKey)
}

func startMjpegTranscoderCmd(hub *FrameHub, cmd *exec.Cmd, initialKey *HevcPacket) (*mjpegTranscoder, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}

	t := &mjpegTranscoder{
		hub:        hub,
		cmd:        cmd,
		stdin:      stdin,
		feedCh:     make(chan *HevcPacket, 3),
		done:       make(chan struct{}),
		writerDone: make(chan struct{}),
		stopCh:     make(chan struct{}),
		curW:       960,
		curH:       720,
		needKey:    true,
	}

	// Stdout JPEG parser
	go func() {
		defer close(t.done)
		var acc []byte
		tmp := make([]byte, 65536)
		for {
			n, err := stdout.Read(tmp)
			if n > 0 {
				acc = append(acc, tmp[:n]...)
				for {
					soi := bytes.Index(acc, []byte{0xff, 0xd8})
					if soi < 0 {
						acc = acc[:0]
						break
					}
					if soi > 0 {
						acc = acc[soi:]
					}
					eoi := bytes.Index(acc[2:], []byte{0xff, 0xd9})
					if eoi < 0 {
						break
					}
					jpg := make([]byte, eoi+4)
					copy(jpg, acc[:eoi+4])
					acc = acc[eoi+4:]

					t.metaMu.Lock()
					s, p, w, hh, rl := t.curSeq, t.curPts, t.curW, t.curH, t.curRaw
					t.metaMu.Unlock()
					hub.Update(jpg, s, p, w, hh, rl)
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// Non-blocking stdin writer (sole owner of t.stdin) so slow MJPEG transcode never stalls WebCodecs WS fanout
	go func() {
		defer close(t.writerDone)
		defer func() { _ = t.stdin.Close() }()
		for {
			select {
			case <-t.stopCh:
				return
			case <-t.done:
				return
			case pkt := <-t.feedCh:
				t.metaMu.Lock()
				t.curSeq, t.curPts, t.curW, t.curH, t.curRaw = pkt.Seq, pkt.PtsUS*1000, pkt.W, pkt.H, len(pkt.NAL)
				t.metaMu.Unlock()
				if _, err := t.stdin.Write(pkt.NAL); err != nil {
					go t.Stop()
					return
				}
			}
		}
	}()

	if initialKey != nil {
		t.Enqueue(initialKey)
	}
	return t, nil
}

func (t *mjpegTranscoder) Alive() bool {
	if t == nil {
		return false
	}
	select {
	case <-t.done:
		return false
	case <-t.stopCh:
		return false
	default:
		return true
	}
}

func (t *mjpegTranscoder) Enqueue(pkt *HevcPacket) {
	if !t.Alive() || pkt == nil {
		return
	}
	t.metaMu.Lock()
	need := t.needKey
	t.metaMu.Unlock()
	if need && !pkt.IsKey {
		return
	}
	select {
	case t.feedCh <- pkt:
		if pkt.IsKey {
			t.metaMu.Lock()
			t.needKey = false
			t.metaMu.Unlock()
		}
	default:
		// Transcoder is behind (e.g. 60fps input on Cortex-A55): drain and resync on next keyframe
		for {
			select {
			case <-t.feedCh:
			default:
				goto drained
			}
		}
	drained:
		if pkt.IsKey {
			select {
			case t.feedCh <- pkt:
				t.metaMu.Lock()
				t.needKey = false
				t.metaMu.Unlock()
			default:
				t.metaMu.Lock()
				t.needKey = true
				t.metaMu.Unlock()
			}
		} else {
			t.metaMu.Lock()
			t.needKey = true
			t.metaMu.Unlock()
		}
	}
}

func (t *mjpegTranscoder) Stop() {
	if t == nil {
		return
	}
	t.stopOne.Do(func() {
		close(t.stopCh)
		if t.cmd.Process != nil {
			_ = t.cmd.Process.Kill()
		}
		<-t.done
		<-t.writerDone
		_ = t.cmd.Wait()
	})
}

// runFrontLoop reads Front H.265 frames from SHM ONLY when at least one WebCodecs WS
// or MJPEG viewer is connected. Auto-prefers 60fps /data/main/image_stream whenever active,
// seamlessly falling back to always-on 10fps /data/image/head_front_encoded.
func (e *LiveEngine) runFrontLoop() {
	const (
		mainRingPath = "/dev/shm/md_bus_v2__data_main_image__stream"
		headRingPath = "/dev/shm/md_bus_v2__data_image_head__front__encoded"
	)
	var mainRing, headRing *ShmRing
	var myGen int64
	buf := make([]byte, 0, 256*1024)

	var ff *mjpegTranscoder
	ffIdleSince := time.Time{}
	ffRetryAfter := time.Time{}

	activeSrc := ""
	var mainLastHead uint64
	var mainLastMove time.Time
	var lastProbe time.Time
	var cachedParams []byte
	var synthPtsUS uint64

	cleanupAll := func() {
		if ff != nil {
			ff.Stop()
			ff = nil
		}
		if mainRing != nil {
			mainRing.Close()
			mainRing = nil
		}
		if headRing != nil {
			headRing.Close()
			headRing = nil
		}
	}
	defer cleanupAll()

	for {
		select {
		case <-e.stopCh:
			return
		default:
		}

		if g := atomic.LoadInt64(&e.ringGen); g != myGen {
			if ff != nil {
				ff.Stop()
				ff = nil
			}
			if mainRing != nil {
				mainRing.Close()
				mainRing = nil
			}
			if headRing != nil {
				headRing.Close()
				headRing = nil
			}
			activeSrc = ""
			cachedParams = nil
			mainLastHead = 0
			mainLastMove = time.Time{}
			e.frontHevc.ClearLastKey()
			myGen = g
		}

		mjpegV := atomic.LoadInt32(&e.front.viewers)
		wsV := e.frontHevc.Viewers()

		// Manage on-demand ffmpeg lifecycle (ONLY needed for MJPEG viewers)
		if mjpegV == 0 {
			if ff != nil {
				if ffIdleSince.IsZero() {
					ffIdleSince = time.Now()
				} else if time.Since(ffIdleSince) > 3*time.Second {
					ff.Stop()
					ff = nil
					ffIdleSince = time.Time{}
				}
			}
		} else {
			ffIdleSince = time.Time{}
			if ff != nil && !ff.Alive() {
				ff.Stop()
				ff = nil
			}
			if ff == nil && time.Now().After(ffRetryAfter) {
				var err error
				ff, err = startMjpegTranscoder(e.front, e.frontHevc.LastKey())
				if err != nil {
					log.Printf("[front] failed to start ffmpeg: %v", err)
					ffRetryAfter = time.Now().Add(2 * time.Second)
				}
			}
		}

		// Zero-CPU idle sleep when no viewers at all
		if mjpegV == 0 && wsV == 0 {
			if activeSrc != "" {
				activeSrc = ""
				cachedParams = nil
				e.frontHevc.ClearLastKey()
				e.setFrontSource("idle")
			}
			if !e.sleep(120 * time.Millisecond) {
				return
			}
			continue
		}

		now := time.Now()
		// Lazily open/re-probe missing SHM rings once per second
		if now.Sub(lastProbe) >= time.Second {
			lastProbe = now
			if mainRing == nil {
				if r := tryOpenRing(mainRingPath); r != nil {
					mainRing = r
					mainLastHead = r.HeadSeq()
					mainLastMove = time.Time{}
				}
			}
			if headRing == nil {
				headRing = tryOpenRing(headRingPath)
			}
			e.setRingStatus("front", mainRing != nil || headRing != nil)
			e.setRingStatus("front_main", mainRing != nil)
		}

		// Check whether 60fps main_image_stream is actively advancing
		if mainRing != nil {
			mh := mainRing.HeadSeq()
			if mh != mainLastHead {
				if mainLastHead != 0 {
					mainLastMove = now
				}
				mainLastHead = mh
			}
		}

		wantSrc := "head_10fps"
		// Prefer 60fps main_image_stream whenever advancing for WebCodecs WS (0% X5 CPU).
		// For MJPEG-only viewers (single-core Cortex-A55 ffmpeg ceiling is ~10fps),
		// prefer steady 10fps head_front_encoded when available to avoid 60fps queue drops & IDR stalls.
		mainActive := mainRing != nil && !mainLastMove.IsZero() && now.Sub(mainLastMove) < 650*time.Millisecond
		if mainActive && (wsV > 0 || headRing == nil) {
			wantSrc = "main_60fps"
		} else if headRing == nil && mainRing != nil {
			wantSrc = "main_60fps"
		}

		var ring *ShmRing
		var parseFn func([]byte) (*FrontH265Meta, bool)
		is60 := wantSrc == "main_60fps"
		if is60 {
			ring = mainRing
			parseFn = ParseMainImageStream
		} else {
			ring = headRing
			parseFn = ParseFrontH265
		}
		if ring == nil {
			if !e.sleep(200 * time.Millisecond) {
				return
			}
			continue
		}

		// On startup or source switch, jump straight to the MOST RECENT keyframe (never full-ring rewind!)
		if wantSrc != activeSrc {
			activeSrc = wantSrc
			cachedParams = nil
			e.frontHevc.ClearLastKey()
			e.setFrontSource(activeSrc)
			ring.lastSeq, buf = seekLatestKeyframe(ring, parseFn, buf)
			if ff != nil {
				ff.metaMu.Lock()
				ff.needKey = true
				ff.metaMu.Unlock()
			}
		}

		head := ring.HeadSeq()
		if head <= ring.lastSeq {
			if is60 {
				time.Sleep(3 * time.Millisecond)
			} else {
				time.Sleep(8 * time.Millisecond)
			}
			continue
		}

		// If we somehow fell behind by more than ring capacity, jump straight to latest IDR (no backlog dump!)
		if head-ring.lastSeq > uint64(ring.cap) {
			ring.lastSeq, buf = seekLatestKeyframe(ring, parseFn, buf)
			if ring.lastSeq >= head {
				continue
			}
		}

		for ring.lastSeq < head {
			ring.lastSeq++
			p, ok := ring.ReadSeq(ring.lastSeq, buf)
			if !ok {
				continue
			}
			buf = p
			fm, ok := parseFn(p)
			if !ok || len(fm.NAL) < 5 {
				continue
			}

			hasIRAP, hasParams := HevcNalInfo(fm.NAL)
			nal := fm.NAL
			if hasParams {
				if ps := ExtractHevcParamSets(nal); len(ps) > 0 {
					cachedParams = ps
				}
			} else if hasIRAP && len(cachedParams) > 0 {
				// Guarantee VPS/SPS/PPS precede every IRAP so WebCodecs & ffmpeg always decode cleanly
				combined := make([]byte, len(cachedParams)+len(nal))
				copy(combined, cachedParams)
				copy(combined[len(cachedParams):], nal)
				nal = combined
				hasParams = true
			}

			ptsUS := fm.PtsNS / 1000
			if ptsUS == 0 {
				step := uint64(100000)
				if is60 {
					step = 16667
				}
				synthPtsUS += step
				ptsUS = synthPtsUS
			} else {
				synthPtsUS = ptsUS
			}
			w, hh := fm.Width, fm.Height
			if w <= 0 || hh <= 0 {
				w, hh = 960, 720
			}

			pkt := BuildHevcPacket(nal, fm.Seq, ptsUS, w, hh, hasIRAP, is60, hasParams)
			e.frontHevc.Publish(pkt)
			if ff != nil {
				ff.Enqueue(pkt)
			}
		}
	}
}

func (e *LiveEngine) runStereoLoop(name, ringPath string, hub *FrameHub) {
	var ring *ShmRing
	defer func() {
		if ring != nil {
			ring.Close()
		}
	}()
	var myGen int64
	metaBuf := make([]byte, 0, 1024)
	pixBuf := make([]byte, 0, 640*480)
	var jpgBuf bytes.Buffer
	interval := time.Second / time.Duration(maxInt(1, e.stereoFPS))

	for {
		select {
		case <-e.stopCh:
			return
		default:
		}
		if g := atomic.LoadInt64(&e.ringGen); g != myGen {
			if ring != nil {
				ring.Close()
				ring = nil
			}
			myGen = g
		}
		if e.mem == nil || atomic.LoadInt32(&hub.viewers) == 0 {
			if !e.sleep(150 * time.Millisecond) {
				return
			}
			continue
		}
		if ring == nil {
			ring = tryOpenRing(ringPath)
			e.setRingStatus(name, ring != nil)
			if ring == nil {
				if !e.sleep(1 * time.Second) {
					return
				}
				continue
			}
		}
		p, head, ok := ring.ReadLatest(metaBuf)
		if !ok || head == ring.lastSeq {
			if !e.sleep(15 * time.Millisecond) {
				return
			}
			continue
		}
		metaBuf = p
		ring.lastSeq = head
		sm, ok := ParseStereoImageMeta(p)
		if !ok {
			continue
		}
		raw, err := e.mem.Read(sm.PhysAddr, sm.Width*sm.Height, pixBuf)
		if err != nil {
			if !e.sleep(100 * time.Millisecond) {
				return
			}
			continue
		}
		pixBuf = raw
		gray := &image.Gray{
			Pix:    raw,
			Stride: sm.Width,
			Rect:   image.Rect(0, 0, sm.Width, sm.Height),
		}
		jpgBuf.Reset()
		if err := jpeg.Encode(&jpgBuf, gray, &jpeg.Options{Quality: 72}); err == nil {
			out := make([]byte, jpgBuf.Len())
			copy(out, jpgBuf.Bytes())
			hub.Update(out, sm.Seq, sm.PtsNS, sm.Width, sm.Height, len(out))
			e.updateStereoSync()
		}
		if !e.sleep(interval) {
			return
		}
	}
}

func (e *LiveEngine) updateStereoSync() {
	e.left.mu.Lock()
	lp := e.left.ptsNS
	e.left.mu.Unlock()
	e.right.mu.Lock()
	rp := e.right.ptsNS
	e.right.mu.Unlock()
	if lp > 0 && rp > 0 {
		diff := float64(int64(lp)-int64(rp)) / 1e6
		e.mu.Lock()
		e.syncMs = roundN(diff, 2)
		e.mu.Unlock()
	}
}

func RenderDepthJPEG(df *DepthFrame) []byte {
	scale := 4
	outW, outH := df.Width*scale, df.Height*scale
	img := image.NewRGBA(image.Rect(0, 0, outW, outH))
	visMax := df.ScaleM
	if visMax > 6.0 {
		visMax = 6.0
	}
	for y := 0; y < df.Height; y++ {
		for x := 0; x < df.Width; x++ {
			v := df.Raw[y*df.Width+x]
			var c color.RGBA
			if v == 0 {
				c = color.RGBA{18, 18, 22, 255}
			} else {
				dm := (float64(v) / 65535.0) * df.ScaleM
				norm := (dm - 0.15) / (visMax - 0.15)
				if norm < 0 {
					norm = 0
				} else if norm > 1 {
					norm = 1
				}
				idx := int((1.0 - norm) * 255.0)
				rgb := turboLUT[idx]
				c = color.RGBA{rgb[0], rgb[1], rgb[2], 255}
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetRGBA(x*scale+dx, y*scale+dy, c)
				}
			}
		}
	}
	// White center crosshair
	cx, cy := outW/2, outH/2
	wht := color.RGBA{255, 255, 255, 255}
	for d := -10; d <= 10; d++ {
		img.SetRGBA(cx+d, cy, wht)
		img.SetRGBA(cx, cy+d, wht)
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	return buf.Bytes()
}

func (e *LiveEngine) runDepthLoop() {
	const ringPath = "/dev/shm/md_bus_v2__data_log_vae__depth__data"
	var ring *ShmRing
	defer func() {
		if ring != nil {
			ring.Close()
		}
	}()
	var myGen int64
	buf := make([]byte, 0, 16384)
	interval := time.Second / time.Duration(maxInt(1, e.depthFPS))

	for {
		select {
		case <-e.stopCh:
			return
		default:
		}
		if g := atomic.LoadInt64(&e.ringGen); g != myGen {
			if ring != nil {
				ring.Close()
				ring = nil
			}
			myGen = g
		}
		if ring == nil {
			ring = tryOpenRing(ringPath)
			e.setRingStatus("depth", ring != nil)
			if ring == nil {
				if !e.sleep(1 * time.Second) {
					return
				}
				continue
			}
		}
		p, head, ok := ring.ReadLatest(buf)
		if ok && head != ring.lastSeq {
			buf = p
			ring.lastSeq = head
			if df, ok := ParseDepthFrame(p); ok {
				e.mu.Lock()
				e.lastDepth = df
				e.updatedAt["depth"] = time.Now().UnixMilli()
				e.mu.Unlock()
				if atomic.LoadInt32(&e.depth.viewers) > 0 {
					jpg := RenderDepthJPEG(df)
					e.depth.Update(jpg, head, 0, df.Width, df.Height, len(jpg))
				}
			}
		}
		if !e.sleep(interval) {
			return
		}
	}
}

func readThermalC(path string) float64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return roundN(float64(v)/1000.0, 1)
}

func readDiskGB(path string) [2]float64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return [2]float64{}
	}
	tot := float64(st.Blocks) * float64(st.Bsize) / (1024 * 1024 * 1024)
	free := float64(st.Bavail) * float64(st.Bsize) / (1024 * 1024 * 1024)
	return [2]float64{roundN(tot-free, 2), roundN(tot, 2)}
}

func (e *LiveEngine) runOverlayAndTelemLoop() {
	paths := map[string]string{
		"pmu":       "/dev/shm/md_bus_v2__data_pmu_data",
		"camst":     "/dev/shm/md_bus_v2__status_camera_status",
		"control":   "/dev/shm/md_bus_v2__status_control_status",
		"cam_imu":   "/dev/shm/md_bus_v2__data_camera_imu__data",
		"pose":      "/dev/shm/md_bus_v2__data_robot_pose__worldframe",
		"targets":   "/dev/shm/md_bus_v2__data_tracking_target__data",
		"keypoints": "/dev/shm/md_bus_v2__data_target_person__keypoints",
		"gesture":   "/dev/shm/md_bus_v2__data_target_gesture",
	}
	rings := make(map[string]*ShmRing)
	defer func() {
		for _, r := range rings {
			r.Close()
		}
	}()

	buf := make([]byte, 0, 4096)
	tick := time.NewTicker(time.Second / time.Duration(maxInt(1, e.overlayHz)))
	defer tick.Stop()
	lastSlow := time.Time{}
	var myGen int64

	for {
		select {
		case <-e.stopCh:
			return
		case now := <-tick.C:
			if g := atomic.LoadInt64(&e.ringGen); g != myGen {
				for k, r := range rings {
					r.Close()
					delete(rings, k)
				}
				myGen = g
			}
			// Low-power standby: when no SSE clients and no video viewers are connected,
			// skip high-rate SHM polling (still refresh slow telemetry once per 5s).
			hasClients := atomic.LoadInt32(&e.sseClients) > 0 ||
				atomic.LoadInt32(&e.front.viewers) > 0 ||
				e.frontHevc.Viewers() > 0 ||
				atomic.LoadInt32(&e.left.viewers) > 0 ||
				atomic.LoadInt32(&e.right.viewers) > 0 ||
				atomic.LoadInt32(&e.depth.viewers) > 0
			if !hasClients && now.Sub(lastSlow) < 5*time.Second {
				continue
			}
			nowMs := now.UnixMilli()
			// Re-try opening any missing rings once every 2s
			slow := now.Sub(lastSlow) >= time.Second
			if slow {
				lastSlow = now
				for k, p := range paths {
					if rings[k] == nil {
						if r := tryOpenRing(p); r != nil {
							r.lastSeq = 0
							rings[k] = r
							e.setRingStatus(k, true)
						}
					}
				}
				e.mu.Lock()
				e.ddrTempC = readThermalC("/sys/class/thermal/thermal_zone0/temp")
				e.cpuTempC = readThermalC("/sys/class/thermal/thermal_zone1/temp")
				e.blackboxGB = readDiskGB("/blackbox")
				e.internalGB = readDiskGB("/mnt/internal")
				e.deskMode = readDeskModeState()
				e.mu.Unlock()
			}

			if r := rings["control"]; r != nil {
				if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
					buf, r.lastSeq = p, h
					if v, ok := ParseControlStatus(p); ok {
						e.mu.Lock()
						e.control = v
						e.updatedAt["control"] = nowMs
						e.mu.Unlock()
					}
				}
			}
			if r := rings["cam_imu"]; r != nil {
				if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
					buf, r.lastSeq = p, h
					if v, ok := ParseCameraIMU(p); ok {
						e.mu.Lock()
						e.camIMU = v
						e.updatedAt["cam_imu"] = nowMs
						e.mu.Unlock()
					}
				}
			}
			if r := rings["pose"]; r != nil {
				if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
					buf, r.lastSeq = p, h
					if v, ok := ParseRobotPose(p); ok {
						e.mu.Lock()
						e.robotPose = v
						e.updatedAt["pose"] = nowMs
						e.mu.Unlock()
					}
				}
			}
			if r := rings["targets"]; r != nil {
				if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
					buf, r.lastSeq = p, h
					if v, ok := ParseTrackingTargets(p); ok {
						e.mu.Lock()
						e.targets = v
						e.updatedAt["targets"] = nowMs
						e.mu.Unlock()
					}
				}
			}
			if r := rings["keypoints"]; r != nil {
				if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
					buf, r.lastSeq = p, h
					if v, ok := ParsePersonKeypoints(p); ok {
						e.mu.Lock()
						e.keypoints = v
						e.updatedAt["keypoints"] = nowMs
						e.mu.Unlock()
					}
				}
			}
			if r := rings["gesture"]; r != nil {
				if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
					buf, r.lastSeq = p, h
					if v, ok := ParseTargetGesture(p); ok {
						e.mu.Lock()
						e.gesture = v
						e.updatedAt["gesture"] = nowMs
						e.mu.Unlock()
					}
				}
			}
			if slow {
				if r := rings["pmu"]; r != nil {
					if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
						buf, r.lastSeq = p, h
						if v, ok := ParsePmuData(p); ok {
							e.mu.Lock()
							e.pmu = v
							e.updatedAt["pmu"] = nowMs
							e.mu.Unlock()
						}
					}
				}
				if r := rings["camst"]; r != nil {
					if p, h, ok := r.ReadLatest(buf); ok && h != r.lastSeq {
						buf, r.lastSeq = p, h
						if v, ok := ParseCameraStatus(p); ok {
							e.mu.Lock()
							e.camStatus = v
							e.updatedAt["camst"] = nowMs
							e.mu.Unlock()
						}
					}
				}
			}
		}
	}
}

// SampleFrontJPEG returns a recent JPEG frame from the front camera for room-light
// estimation. Fast path reuses a fresh MJPEG frame (<3s old); fallback grabs one
// keyframe from the 10fps front SHM ring and decodes a single JPEG frame on demand.
func (e *LiveEngine) SampleFrontJPEG() []byte {
	if jpg := e.front.FreshSnapshot(3 * time.Second); len(jpg) > 0 {
		return jpg
	}
	if lk := e.frontHevc.LastKey(); lk != nil && len(lk.NAL) > 16 {
		if jpg := decodeSingleHevcKeyframeToJPEG(lk.NAL); len(jpg) > 0 {
			return jpg
		}
	}
	ring := tryOpenRing("/dev/shm/md_bus_v2__data_image_head__front__encoded")
	if ring == nil {
		return nil
	}
	defer ring.Close()
	buf := make([]byte, 0, 256*1024)
	startSeq, buf := seekLatestKeyframe(ring, ParseFrontH265, buf)
	head := ring.HeadSeq()
	if startSeq < head {
		if p, ok := ring.ReadSeq(startSeq+1, buf); ok {
			if fm, ok := ParseFrontH265(p); ok && len(fm.NAL) > 16 {
				return decodeSingleHevcKeyframeToJPEG(fm.NAL)
			}
		}
	}
	return nil
}

func (e *LiveEngine) SnapshotState() map[string]any {
	nowMs := time.Now().UnixMilli()
	e.mu.RLock()
	ages := make(map[string]float64, len(e.updatedAt))
	for k, t := range e.updatedAt {
		ages[k] = roundN(float64(nowMs-t)/1000.0, 2)
	}
	var depthSummary *DepthFrame
	if e.lastDepth != nil {
		cp := *e.lastDepth
		cp.Raw = nil
		depthSummary = &cp
	}
	out := map[string]any{
		"pmu":          e.pmu,
		"cam_status":   e.camStatus,
		"control":      e.control,
		"camera_imu":   e.camIMU,
		"robot_pose":   e.robotPose,
		"targets":      e.targets,
		"keypoints":    e.keypoints,
		"gesture":      e.gesture,
		"depth":        depthSummary,
		"cpu_temp_c":   e.cpuTempC,
		"ddr_temp_c":   e.ddrTempC,
		"sync_ms":      e.syncMs,
		"blackbox_gb":  e.blackboxGB,
		"internal_gb":  e.internalGB,
		"desk_mode":    e.deskMode,
		"front_source": e.frontSource,
		"tls_port":     e.tlsPort,
		"ages_s":       ages,
		"cams": map[string]any{
			"front": e.frontCamMeta(),
			"left":  e.camMeta(e.left),
			"right": e.camMeta(e.right),
			"depth": e.camMeta(e.depth),
		},
	}
	e.mu.RUnlock()
	return out
}

func (e *LiveEngine) frontCamMeta() map[string]any {
	m := e.camMeta(e.front)
	hw, hh, hseq, hfps, hkbps, hview := e.frontHevc.Stats()
	mjView := atomic.LoadInt32(&e.front.viewers)
	if hview > 0 || (mjView == 0 && hseq > 0) {
		m["width"] = hw
		m["height"] = hh
		m["seq"] = hseq
		m["fps"] = hfps
		m["kbps"] = hkbps
	}
	m["viewers"] = mjView + hview
	m["mjpeg_viewers"] = mjView
	m["ws_viewers"] = hview
	m["source"] = e.frontSource
	return m
}

func (e *LiveEngine) camMeta(h *FrameHub) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return map[string]any{
		"width":   h.width,
		"height":  h.height,
		"seq":     h.seq,
		"fps":     h.fps,
		"kbps":    h.kbps,
		"viewers": atomic.LoadInt32(&h.viewers),
	}
}

func (e *LiveEngine) ServeSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	atomic.AddInt32(&e.sseClients, 1)
	defer atomic.AddInt32(&e.sseClients, -1)

	tick := time.NewTicker(80 * time.Millisecond) // ~12.5 Hz smooth HUD updates
	defer tick.Stop()
	ctx := r.Context()

	for {
		b, _ := json.Marshal(e.SnapshotState())
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return
		}
		flusher.Flush()
		select {
		case <-ctx.Done():
			return
		case <-e.stopCh:
			return
		case <-tick.C:
		}
	}
}

func (e *LiveEngine) ServeDepthRaw(w http.ResponseWriter, r *http.Request) {
	e.mu.RLock()
	df := e.lastDepth
	e.mu.RUnlock()
	if df == nil {
		http.Error(w, "no depth frame", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{
		"width":    df.Width,
		"height":   df.Height,
		"scale_m":  df.ScaleM,
		"min_m":    df.MinM,
		"center_m": df.CenterM,
		"median_m": df.MedianM,
		"raw":      df.Raw,
	})
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
