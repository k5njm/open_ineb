package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSynthesizeDroidWAVAllPersonasAndStyles(t *testing.T) {
	seed := int64(42)
	for persona := range droidPersonas {
		for _, st := range droidStyleList {
			wav, durS, usedStyle, usedPersona := SynthesizeDroidWAV(st.ID, persona, 0.85, &seed)
			if usedStyle != st.ID || usedPersona != persona {
				t.Fatalf("unexpected canonical %s/%s for %s/%s", usedPersona, usedStyle, persona, st.ID)
			}
			if len(wav) <= 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
				t.Fatalf("invalid WAV header for %s/%s (len=%d)", persona, st.ID, len(wav))
			}
			sr := binary.LittleEndian.Uint32(wav[24:28])
			ch := binary.LittleEndian.Uint16(wav[22:24])
			bps := binary.LittleEndian.Uint16(wav[34:36])
			if sr != 24000 || ch != 1 || bps != 16 {
				t.Fatalf("unexpected format sr=%d ch=%d bps=%d", sr, ch, bps)
			}
			if durS < 0.08 || durS > 2.0 {
				t.Fatalf("unexpected duration %fs for %s/%s", durS, persona, st.ID)
			}
			// Ensure non-silent audio
			var maxAbs int16
			for i := 44; i+1 < len(wav); i += 2 {
				s := int16(binary.LittleEndian.Uint16(wav[i : i+2]))
				if s < 0 {
					s = -s
				}
				if s > maxAbs {
					maxAbs = s
				}
			}
			if maxAbs < 5000 {
				t.Fatalf("too quiet for %s/%s: peak=%d", persona, st.ID, maxAbs)
			}
		}
	}
	// Alias check: owner_greet -> greet
	_, _, used, _ := SynthesizeDroidWAV("owner_greet", "astromech", 0.85, &seed)
	if used != "greet" {
		t.Fatalf("expected owner_greet -> greet, got %q", used)
	}
}

func makeUniformJPEG(t *testing.T, v uint8, hotSpot bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 160; x++ {
			c := v
			if hotSpot && x < 20 && y < 20 {
				c = 255 // <3% bright lamp outlier should be trimmed by 10-90th percentile!
			}
			img.SetRGBA(x, y, color.RGBA{c, c, c, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEyeLightingTrimmedMeanLumaAndCurve(t *testing.T) {
	darkJpg := makeUniformJPEG(t, 18, true)
	lumaDark, ok := MeasureRoomLuma(darkJpg)
	if !ok || math.Abs(lumaDark-18) > 4 {
		t.Fatalf("expected dark luma ~18 (outlier trimmed), got %.1f ok=%v", lumaDark, ok)
	}
	if b := LumaToEyeBrightness(lumaDark); math.Abs(b-0.10) > 0.02 {
		t.Fatalf("expected dark brightness ~0.10, got %.3f", b)
	}
	if LumaLabel(lumaDark, true) != "dark" {
		t.Fatalf("expected label dark")
	}

	normJpg := makeUniformJPEG(t, 120, false)
	lumaNorm, ok := MeasureRoomLuma(normJpg)
	if !ok || math.Abs(lumaNorm-120) > 3 {
		t.Fatalf("expected normal luma ~120, got %.1f ok=%v", lumaNorm, ok)
	}
	if b := LumaToEyeBrightness(120); math.Abs(b-0.55) > 0.005 {
		t.Fatalf("expected 120 luma -> 0.55, got %.3f", b)
	}
	if b := LumaToEyeBrightness(65); math.Abs(b-0.28) > 0.005 {
		t.Fatalf("expected 65 luma -> 0.28, got %.3f", b)
	}
	if b := LumaToEyeBrightness(220); math.Abs(b-0.95) > 0.005 {
		t.Fatalf("expected 220 luma -> 0.95, got %.3f", b)
	}
}

func TestSdkRcJoystickUpperBitsAndJumpHoldCooldown(t *testing.T) {
	// Verify official Beni-SDK upper bits: b54..55 max_speed, b56..57 nav_flag, b62 jump_mode
	w := PackRcJoystickWord(CtrlCmdInput{
		Height:      0.337,
		LocoProfile: 2, // sport
		NavFlag:     1, // obstacle avoidance
		ActionTrig:  1, // jump_cmd
		JumpMode:    1, // standing long jump
		TargetState: 3, // standing
	})
	if (w>>50)&1 != 1 {
		t.Fatalf("expected bit 50 jump_cmd=1")
	}
	if (w>>54)&3 != 2 {
		t.Fatalf("expected b54..55 max_speed=2, got %d", (w>>54)&3)
	}
	if (w>>56)&3 != 1 {
		t.Fatalf("expected b56..57 nav_flag=1 (OA), got %d", (w>>56)&3)
	}
	if (w>>62)&1 != 1 {
		t.Fatalf("expected bit 62 jump_mode=1 (long jump)")
	}

	// Verify 10-frame jump hold, standing long jump speed zeroing, and 0.42s cooldown
	rc := NewRemoteController()
	defer rc.Stop()

	t0 := time.Now()
	rc.mu.Lock()
	if !rc.triggerJumpLocked(t0, 1) {
		t.Fatal("first jump should be accepted")
	}
	// Duplicate during hold/cooldown must be rejected
	if rc.triggerJumpLocked(t0.Add(100*time.Millisecond), 0) {
		t.Fatal("jump during cooldown should be rejected")
	}
	for frame := 1; frame <= 10; frame++ {
		cmd := CtrlCmdInput{VelX: 0.6, YawRate: 0.3, TargetState: 3}
		rc.stepJumpLocked(t0.Add(time.Duration(frame*20)*time.Millisecond), &cmd)
		if cmd.ActionTrig != 1 || cmd.JumpMode != 1 {
			t.Fatalf("frame %d: expected jump_cmd=1 & jump_mode=1", frame)
		}
		if cmd.VelX != 0 || cmd.YawRate != 0 {
			t.Fatalf("frame %d: standing long jump must zero speed (<0.1 m/s)", frame)
		}
	}
	// Frame 11 must clear jump_cmd and jump_mode
	cmd11 := CtrlCmdInput{VelX: 0.6, TargetState: 3}
	rc.stepJumpLocked(t0.Add(220*time.Millisecond), &cmd11)
	if cmd11.ActionTrig != 0 || cmd11.JumpMode != 0 || cmd11.VelX != 0.6 {
		t.Fatalf("frame 11: expected jump cleared and vel restored, got %+v", cmd11)
	}
	// Still in 420ms cooldown at 300ms
	if rc.triggerJumpLocked(t0.Add(300*time.Millisecond), 0) {
		t.Fatal("jump at 300ms should still be in 420ms cooldown")
	}
	// Allowed after 420ms cooldown
	if !rc.triggerJumpLocked(t0.Add(430*time.Millisecond), 0) {
		t.Fatal("jump at 430ms should succeed")
	}
	rc.mu.Unlock()
}

func TestRemoteControllerDisarmAndEStopDrainAndResetJump(t *testing.T) {
	dir := t.TempDir()
	outFile := filepath.Join(dir, "rc_lines.txt")

	rc := NewRemoteController()
	defer rc.Stop()
	// Simulate md_busmon startup latency (~40ms) before reading stdin to EOF
	rc.cmdFactory = func() *exec.Cmd {
		return exec.Command("sh", "-c", "sleep 0.04; cat >> \"$1\"", "sh", outFile)
	}

	// Arm RC, trigger a standing long jump, then immediately disarm mid-jump
	req := httptest.NewRequest(http.MethodPost, "/api/ctrl/engage", strings.NewReader(`{"engaged":true}`))
	rec := httptest.NewRecorder()
	rc.HandleEngage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("engage failed: %d %s", rec.Code, rec.Body.String())
	}

	rc.mu.Lock()
	rc.curCmd.VelX = 0.8
	if !rc.triggerJumpLocked(time.Now(), 1) {
		rc.mu.Unlock()
		t.Fatal("expected jump to trigger")
	}
	rc.sendOnceLocked(rc.curCmd) // ensure process is started
	rc.mu.Unlock()

	// Disarm must reset jumpHoldLeft/jumpHoldMode and let child drain final zero-vel line
	req = httptest.NewRequest(http.MethodPost, "/api/ctrl/engage", strings.NewReader(`{"engaged":false}`))
	rec = httptest.NewRecorder()
	rc.HandleEngage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disarm failed: %d %s", rec.Code, rec.Body.String())
	}

	rc.mu.Lock()
	if rc.jumpHoldLeft != 0 || rc.jumpHoldMode != 0 {
		rc.mu.Unlock()
		t.Fatalf("expected jump state cleared on disarm, got left=%d mode=%d", rc.jumpHoldLeft, rc.jumpHoldMode)
	}
	// Also confirm re-engaging clears any residual jump state
	rc.jumpHoldLeft = 5
	rc.jumpHoldMode = 1
	rc.mu.Unlock()

	req = httptest.NewRequest(http.MethodPost, "/api/ctrl/engage", strings.NewReader(`{"engaged":true}`))
	rec = httptest.NewRecorder()
	rc.HandleEngage(rec, req)
	rc.mu.Lock()
	if rc.jumpHoldLeft != 0 || rc.jumpHoldMode != 0 {
		rc.mu.Unlock()
		t.Fatalf("expected jump state cleared on engage, got left=%d mode=%d", rc.jumpHoldLeft, rc.jumpHoldMode)
	}
	rc.mu.Unlock()

	// Disarm cleanly so no subprocess is left running before swapping cmdFactory
	req = httptest.NewRequest(http.MethodPost, "/api/ctrl/engage", strings.NewReader(`{"engaged":false}`))
	rec = httptest.NewRecorder()
	rc.HandleEngage(rec, req)

	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("expected child process to drain stdin before exit: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 drained lines (active + final zero-vel), got %d", len(lines))
	}
	lastPkt, err := hex.DecodeString(lines[len(lines)-1])
	if err != nil || len(lastPkt) != 56 {
		t.Fatalf("invalid final packet: len=%d err=%v", len(lastPkt), err)
	}
	word := binary.LittleEndian.Uint64(lastPkt[48:56])
	ch0 := word & 0x7ff // VelX neutral == 1000
	if ch0 != 1000 {
		t.Fatalf("expected final disarm packet neutral ch0=1000, got %d", ch0)
	}

	// Verify E-STOP also drains all 3 stop frames when spawning a fresh process
	estopFile := filepath.Join(dir, "estop_lines.txt")
	rc.mu.Lock()
	rc.cmdFactory = func() *exec.Cmd {
		return exec.Command("sh", "-c", "sleep 0.05; cat > \"$1\"", "sh", estopFile)
	}
	rc.mu.Unlock()
	req = httptest.NewRequest(http.MethodPost, "/api/ctrl/estop", nil)
	rec = httptest.NewRecorder()
	rc.HandleEStop(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("estop failed: %d", rec.Code)
	}
	eraw, err := os.ReadFile(estopFile)
	if err != nil {
		t.Fatalf("expected estop child to drain stdin: %v", err)
	}
	elines := strings.Split(strings.TrimSpace(string(eraw)), "\n")
	if len(elines) != 3 {
		t.Fatalf("expected 3 drained E-STOP packets, got %d", len(elines))
	}
}

func TestSafeMediaPathAndUploadRejectsXSSAndControlChars(t *testing.T) {
	badNames := []string{
		"",
		".",
		"..",
		"../etc/passwd",
		"a/b.wav",
		`foo<img src=x onerror=alert(1)>.wav`,
		"Nick's clip.wav",
		`clip"quote.wav`,
		"clip`tick.wav",
		"bad\nname.wav",
		"bad\x00name.wav",
	}
	for _, name := range badNames {
		if _, err := safeMediaPath("uploads", name); err == nil {
			t.Fatalf("safeMediaPath accepted unsafe filename %q", name)
		}
	}
	if _, err := safeMediaPath("uploads", "clip_01 (ok).wav"); err != nil {
		t.Fatalf("safeMediaPath rejected valid filename: %v", err)
	}

	// Verify handleMediaUpload rejects unsafe filenames and accepts clean ones
	origUploads := mediaAreas["uploads"]
	tmpDir := t.TempDir()
	mediaAreas["uploads"] = tmpDir
	t.Cleanup(func() { mediaAreas["uploads"] = origUploads })

	makeUploadReq := func(fname string) *http.Request {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, err := mw.CreateFormFile("file", fname)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte("hello"))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/media/upload?area=uploads", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		return req
	}

	rec := httptest.NewRecorder()
	handleMediaUpload(rec, makeUploadReq(`<svg onload=alert(1)>.wav`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for XSS upload filename, got %d (%s)", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handleMediaUpload(rec, makeUploadReq(`safe_clip-1.wav`))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for clean upload filename, got %d (%s)", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "safe_clip-1.wav")); err != nil {
		t.Fatalf("uploaded file missing: %v", err)
	}
}

func TestRestartCameraResetsLiveEngineRings(t *testing.T) {
	orig := restartCameraCmd
	restartCameraCmd = func() *exec.Cmd { return exec.Command("true") }
	t.Cleanup(func() { restartCameraCmd = orig })

	live := NewLiveEngine(8, 5, 20)
	before := atomic.LoadInt64(&live.ringGen)
	h := makeRestartCameraHandler(live)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/api/system/restart-camera", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if after := atomic.LoadInt64(&live.ringGen); after != before+1 {
		t.Fatalf("expected ringGen to increment from %d to %d, got %d", before, before+1, after)
	}
}
