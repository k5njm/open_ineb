package main

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeAnnexBNAL(nalType byte, body []byte) []byte {
	out := []byte{0x00, 0x00, 0x00, 0x01, (nalType & 0x3f) << 1, 0x01}
	return append(out, body...)
}

func TestParseMainImageStreamAndHevcHelpers(t *testing.T) {
	vps := makeAnnexBNAL(32, []byte{0xaa, 0xbb})
	sps := makeAnnexBNAL(33, []byte{0xcc, 0xdd})
	pps := makeAnnexBNAL(34, []byte{0xee})
	idr := makeAnnexBNAL(19, []byte{0x11, 0x22, 0x33, 0x44})
	keyAU := append(append(append(append([]byte(nil), vps...), sps...), pps...), idr...)

	// Simulate live /data/main/image_stream MRF1 slot: 338-byte header + Annex-B payload,
	// with MRF1 magic at +0x00, u32 seq at +0x0c, u64 pts_ns at +0x2a, and u32 payload_len at +82.
	msg := make([]byte, 338+len(keyAU))
	copy(msg[0:4], []byte("MRF1"))
	binary.LittleEndian.PutUint32(msg[0x0c:0x10], 14965)
	binary.LittleEndian.PutUint64(msg[0x2a:0x32], 366016424894)
	binary.LittleEndian.PutUint32(msg[82:86], uint32(len(keyAU)))
	copy(msg[338:], keyAU)

	fm, ok := ParseMainImageStream(msg)
	if !ok {
		t.Fatal("ParseMainImageStream failed")
	}
	if fm.Seq != 14965 || fm.PtsNS != 366016424894 || fm.Width != 960 || fm.Height != 720 {
		t.Fatalf("unexpected meta: %+v", fm)
	}
	if !bytes.Equal(fm.NAL, keyAU) {
		t.Fatalf("NAL mismatch: got %d bytes want %d", len(fm.NAL), len(keyAU))
	}

	hasIRAP, hasParams := HevcNalInfo(fm.NAL)
	if !hasIRAP || !hasParams || !IsHevcKeyFrame(fm.NAL) {
		t.Fatalf("expected IRAP+param sets, got irap=%v params=%v", hasIRAP, hasParams)
	}
	ps := ExtractHevcParamSets(fm.NAL)
	wantPS := append(append(append([]byte(nil), vps...), sps...), pps...)
	if !bytes.Equal(ps, wantPS) {
		t.Fatalf("ExtractHevcParamSets mismatch: got %x want %x", ps, wantPS)
	}

	// Non-keyframe TRAIL_R (type 1)
	trail := makeAnnexBNAL(1, []byte{0x99, 0x88, 0x77})
	hasIRAP, hasParams = HevcNalInfo(trail)
	if hasIRAP || hasParams || IsHevcKeyFrame(trail) {
		t.Fatalf("TRAIL_R wrongly flagged as keyframe: irap=%v params=%v", hasIRAP, hasParams)
	}
}

func TestSeekLatestKeyframeSkipsStaleBacklog(t *testing.T) {
	// Build an in-memory V26.12 ShmRing (cap=8, slotSize=256, hdrSize=0x2c0)
	const capN = 8
	const slotSz = 256
	const hdrSz = 0x2c0
	mem := make([]byte, hdrSz+capN*slotSz)
	r := &ShmRing{
		data:     mem,
		hdrSize:  hdrSz,
		cap:      capN,
		slotSize: slotSz,
	}

	writeSlot := func(seq uint64, nal []byte) {
		// Build ParseFrontH265 payload
		payload := make([]byte, 0x40+len(nal))
		binary.LittleEndian.PutUint64(payload[0x08:0x10], seq)
		binary.LittleEndian.PutUint32(payload[0x30:0x34], uint32(len(nal)))
		binary.LittleEndian.PutUint16(payload[0x34:0x36], 960)
		binary.LittleEndian.PutUint16(payload[0x36:0x38], 720)
		copy(payload[0x40:], nal)

		idx := (seq - 1) % capN
		off := hdrSz + int(idx)*slotSz
		binary.LittleEndian.PutUint32(mem[off:off+4], uint32(len(payload)))
		copy(mem[off+4:off+4+len(payload)], payload)
		binary.LittleEndian.PutUint64(mem[0:8], seq)
	}

	keyNAL := append(makeAnnexBNAL(32, []byte{1}), makeAnnexBNAL(19, []byte{2})...)
	deltaNAL := makeAnnexBNAL(1, []byte{3})

	// Put keyframes at seq 11 and seq 15, deltas elsewhere, head at seq 17
	for seq := uint64(10); seq <= 17; seq++ {
		if seq == 11 || seq == 15 {
			writeSlot(seq, keyNAL)
		} else {
			writeSlot(seq, deltaNAL)
		}
	}

	got, _ := seekLatestKeyframe(r, ParseFrontH265, nil)
	// Expect seq 15 - 1 = 14 (NOT full rewind to 9, and NOT earlier keyframe 11)
	if got != 14 {
		t.Fatalf("seekLatestKeyframe got lastSeq=%d, want 14 (to start at IDR seq 15)", got)
	}
}

func TestWebSocketAcceptAndFraming(t *testing.T) {
	// RFC 6455 section 1.3 canonical test vector
	const rfcKey = "dGhlIHNhbXBsZSBub25jZQ=="
	const wantAccept = "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="
	if got := computeWSAccept(rfcKey); got != wantAccept {
		t.Fatalf("computeWSAccept=%q want %q", got, wantAccept)
	}

	var buf bytes.Buffer
	small := []byte{1, 2, 3, 4}
	if err := writeWSFrame(&buf, 0x2, small); err != nil {
		t.Fatal(err)
	}
	wantSmall := []byte{0x82, 4, 1, 2, 3, 4}
	if !bytes.Equal(buf.Bytes(), wantSmall) {
		t.Fatalf("small frame=%x want %x", buf.Bytes(), wantSmall)
	}

	buf.Reset()
	med := bytes.Repeat([]byte{0xab}, 300)
	if err := writeWSFrame(&buf, 0x2, med); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if len(b) != 4+300 || b[0] != 0x82 || b[1] != 126 || binary.BigEndian.Uint16(b[2:4]) != 300 {
		t.Fatalf("medium frame header invalid: %x (len=%d)", b[:4], len(b))
	}
}

func TestHevcHubPrimingAndBackpressure(t *testing.T) {
	hub := NewHevcHub()
	k1 := BuildHevcPacket(makeAnnexBNAL(19, []byte{1}), 1, 1000, 960, 720, true, false, true)
	d2 := BuildHevcPacket(makeAnnexBNAL(1, []byte{2}), 2, 2000, 960, 720, false, false, false)

	hub.Publish(k1)
	hub.Publish(d2)

	// New subscriber should immediately receive cached lastKey (k1)
	c := hub.subscribe()
	defer hub.unsubscribe(c)
	select {
	case got := <-c.ch:
		if got.Seq != 1 || !got.IsKey || got.Wire[0]&HevcFlagKeyFrame == 0 {
			t.Fatalf("unexpected primed packet: %+v", got)
		}
	default:
		t.Fatal("expected immediate keyframe prime")
	}

	// Overflow subscriber with deltas -> must drop & wait for next keyframe
	for seq := uint64(3); seq <= 15; seq++ {
		hub.Publish(BuildHevcPacket(makeAnnexBNAL(1, []byte{byte(seq)}), seq, seq*1000, 960, 720, false, true, false))
	}
	k16 := BuildHevcPacket(makeAnnexBNAL(19, []byte{16}), 16, 16000, 960, 720, true, true, true)
	hub.Publish(k16)

	var last *HevcPacket
	for {
		select {
		case p := <-c.ch:
			last = p
		default:
			goto done
		}
	}
done:
	if last == nil || last.Seq != 16 || !last.IsKey || last.Wire[0]&HevcFlagMain60FPS == 0 {
		t.Fatalf("expected clean resync on keyframe 16, got %+v", last)
	}

	// ClearLastKey (used on idle & source switch) must clear cached keyframe and force existing clients to wait for a new keyframe
	hub.ClearLastKey()
	if hub.LastKey() != nil {
		t.Fatal("expected LastKey() == nil after ClearLastKey")
	}
	// Delta from new source must be dropped until a fresh keyframe arrives
	hub.Publish(BuildHevcPacket(makeAnnexBNAL(1, []byte{17}), 17, 17000, 960, 720, false, false, false))
	select {
	case p := <-c.ch:
		t.Fatalf("expected delta after ClearLastKey to be skipped, got seq=%d", p.Seq)
	default:
	}
	k18 := BuildHevcPacket(makeAnnexBNAL(19, []byte{18}), 18, 18000, 960, 720, true, false, true)
	hub.Publish(k18)
	select {
	case p := <-c.ch:
		if p.Seq != 18 || !p.IsKey {
			t.Fatalf("expected new keyframe seq=18, got %+v", p)
		}
	default:
		t.Fatal("expected client to receive new keyframe after ClearLastKey")
	}
}

func TestSelfSignedTLSCertCreateAndReload(t *testing.T) {
	dir := t.TempDir()
	cp := filepath.Join(dir, "test.crt")
	kp := filepath.Join(dir, "test.key")
	c1, err := loadOrCreateSelfSignedCert(cp, kp)
	if err != nil {
		t.Fatalf("create cert failed: %v", err)
	}
	c2, err := loadOrCreateSelfSignedCert(cp, kp)
	if err != nil {
		t.Fatalf("reload cert failed: %v", err)
	}
	if !bytes.Equal(c1.Certificate[0], c2.Certificate[0]) {
		t.Fatal("expected cached cert reuse on reload")
	}
}

func TestCSRFProtectionAndWebSocketOriginCheck(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	protected := csrfProtect(okHandler)

	cases := []struct {
		name       string
		method     string
		path       string
		host       string
		origin     string
		fetchSite  string
		ctype      string
		wantStatus int
	}{
		{
			name:       "cross-origin Origin blocked on RC engage",
			method:     http.MethodPost,
			path:       "/api/ctrl/engage",
			host:       "192.168.7.1:8090",
			origin:     "https://evil.example",
			ctype:      "application/json",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "null Origin blocked on estop",
			method:     http.MethodPost,
			path:       "/api/ctrl/estop",
			host:       "192.168.7.1:8090",
			origin:     "null",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "Sec-Fetch-Site cross-site blocked on DELETE",
			method:     http.MethodDelete,
			path:       "/api/sorties/sortie_0001",
			host:       "192.168.7.1:8090",
			fetchSite:  "cross-site",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "text/plain CORS-safelisted POST blocked on JSON endpoint",
			method:     http.MethodPost,
			path:       "/api/ctrl/engage",
			host:       "192.168.7.1:8090",
			origin:     "http://192.168.7.1:8090",
			fetchSite:  "same-origin",
			ctype:      "text/plain; charset=utf-8",
			wantStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:       "same-origin JSON POST allowed",
			method:     http.MethodPost,
			path:       "/api/ctrl/engage",
			host:       "192.168.7.1:8090",
			origin:     "http://192.168.7.1:8090",
			fetchSite:  "same-origin",
			ctype:      "application/json; charset=utf-8",
			wantStatus: http.StatusOK,
		},
		{
			name:       "same-origin bodyless POST allowed",
			method:     http.MethodPost,
			path:       "/api/ctrl/estop",
			host:       "192.168.7.1:8090",
			origin:     "http://192.168.7.1:8090",
			fetchSite:  "same-origin",
			wantStatus: http.StatusOK,
		},
		{
			name:       "same-origin multipart upload allowed",
			method:     http.MethodPost,
			path:       "/api/media/upload",
			host:       "192.168.7.1:8090",
			origin:     "http://192.168.7.1:8090",
			fetchSite:  "same-origin",
			ctype:      "multipart/form-data; boundary=abc",
			wantStatus: http.StatusOK,
		},
		{
			name:       "GET navigation allowed even with cross-site Sec-Fetch-Site",
			method:     http.MethodGet,
			path:       "/",
			host:       "192.168.7.1:8090",
			fetchSite:  "cross-site",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, strings.NewReader("{}"))
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			if tc.ctype != "" {
				req.Header.Set("Content-Type", tc.ctype)
			}
			rec := httptest.NewRecorder()
			protected.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}

	// Verify WebSocket upgrade blocks cross-origin requests before hijacking
	wsReq := httptest.NewRequest(http.MethodGet, "http://192.168.7.1:8090/ws/front/hevc", nil)
	wsReq.Host = "192.168.7.1:8090"
	wsReq.Header.Set("Upgrade", "websocket")
	wsReq.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	wsReq.Header.Set("Origin", "https://evil.example")
	wsRec := httptest.NewRecorder()
	if _, _, err := upgradeWebSocket(wsRec, wsReq); err == nil || wsRec.Code != http.StatusForbidden {
		t.Fatalf("expected cross-origin WS upgrade to fail with 403, got code=%d err=%v", wsRec.Code, err)
	}
}

func TestMjpegTranscoderStopRaceFree(t *testing.T) {
	hub := NewFrameHub()
	// Echo stdin to stdout with JPEG markers so both stdout reader and stdin writer are active
	fakeJpg := []byte{0xff, 0xd8, 0x01, 0x02, 0x03, 0xff, 0xd9}
	pkt := BuildHevcPacket(fakeJpg, 1, 1000, 960, 720, true, false, true)

	tr, err := startMjpegTranscoderCmd(hub, exec.Command("cat"), pkt)
	if err != nil {
		t.Fatalf("startMjpegTranscoderCmd failed: %v", err)
	}
	for i := 0; i < 10; i++ {
		tr.Enqueue(BuildHevcPacket(fakeJpg, uint64(i+2), uint64((i+2)*1000), 960, 720, true, false, true))
	}
	// Wait briefly for at least one frame to flow through cat -> hub
	deadline := time.Now().Add(500 * time.Millisecond)
	for len(hub.Snapshot()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !bytes.Equal(hub.Snapshot(), fakeJpg) {
		t.Fatalf("expected echoed JPEG frame, got %x", hub.Snapshot())
	}
	// Concurrent Stop calls must be race-free and respect StdoutPipe Wait ordering
	done := make(chan struct{})
	go func() {
		tr.Stop()
		close(done)
	}()
	tr.Stop()
	<-done
	if tr.Alive() {
		t.Fatal("transcoder should not be alive after Stop")
	}
}

func TestLiveEngineStartStopLifecycle(t *testing.T) {
	eng := NewLiveEngine(8, 5, 20)
	eng.Start()
	time.Sleep(30 * time.Millisecond)
	start := time.Now()
	eng.Stop()
	// Calling Stop twice must be safe
	eng.Stop()
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("LiveEngine.Stop() took too long (%v); worker loops did not exit promptly", elapsed)
	}
}
