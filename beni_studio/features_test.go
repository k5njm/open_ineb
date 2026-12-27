package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"math"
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
