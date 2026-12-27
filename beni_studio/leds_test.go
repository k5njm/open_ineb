package main

import (
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildLedCtrlPacket(t *testing.T) {
	var leds [14]uint32
	leds[0] = 0x180600D1
	leds[3] = 0xFF884422
	leds[13] = 0x000000FF

	tsNS := uint64(1700000000123456000)
	pkt := BuildLedCtrlPacket(42, tsNS, leds)
	if len(pkt) != 112 {
		t.Fatalf("expected 112 bytes, got %d", len(pkt))
	}
	if got := binary.LittleEndian.Uint32(pkt[0:4]); got != 0x00010201 {
		t.Fatalf("magic mismatch: 0x%x", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[4:8]); got != 0x1b1a {
		t.Fatalf("topic id mismatch: 0x%x", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[12:16]); got != 72 {
		t.Fatalf("body len mismatch: %d", got)
	}
	if got := binary.LittleEndian.Uint64(pkt[16:24]); got != tsNS {
		t.Fatalf("ts_ns mismatch: %d", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[44:48]); got != 42 {
		t.Fatalf("seq mismatch: %d", got)
	}
	if got := binary.LittleEndian.Uint64(pkt[48:56]); got != tsNS/1000 {
		t.Fatalf("ts_us mismatch: %d", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[56:60]); got != 0x180600D1 {
		t.Fatalf("led[0] mismatch: 0x%08X", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[56+3*4 : 56+4*4]); got != 0xFF884422 {
		t.Fatalf("led[3] mismatch: 0x%08X", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[56+13*4 : 56+14*4]); got != 0x000000FF {
		t.Fatalf("led[13] mismatch: 0x%08X", got)
	}
}

func TestBuildLedEffectCtrlPacket(t *testing.T) {
	tsNS := uint64(1700000000000000000)
	pkt := BuildLedEffectCtrlPacket(tsNS, 0, 0, "/md/etc/led_daily.csv")
	if len(pkt) != 176 {
		t.Fatalf("expected 176 bytes, got %d", len(pkt))
	}
	if got := binary.LittleEndian.Uint32(pkt[0:4]); got != 0x00010201 {
		t.Fatalf("magic mismatch: 0x%x", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[4:8]); got != 0x1b1a {
		t.Fatalf("topic id mismatch: 0x%x", got)
	}
	if got := binary.LittleEndian.Uint32(pkt[12:16]); got != 136 {
		t.Fatalf("body len mismatch: %d", got)
	}
	if pkt[44] != 0 || pkt[45] != 0 {
		t.Fatalf("action/play_count mismatch: %d %d", pkt[44], pkt[45])
	}
	gotPath := strings.TrimRight(string(pkt[48:176]), "\x00")
	if gotPath != "/md/etc/led_daily.csv" {
		t.Fatalf("csv_path mismatch: %q", gotPath)
	}
}

func TestLedCSVRoundtripAndStockProtection(t *testing.T) {
	dir := t.TempDir()
	store := NewLedStore(dir)

	origLine := "20,00000002,00000002,00000002,180600D1,00000002,00000002,00000002,00000002,00000002,00000002,180600D1,00000002,00000002,00000002\n"
	if err := os.WriteFile(filepath.Join(dir, "led_daily.csv"), []byte(origLine), 0644); err != nil {
		t.Fatal(err)
	}

	frames, isStock, hasBackup, err := store.Load("led_daily.csv")
	if err != nil || len(frames) != 1 || isStock || hasBackup {
		t.Fatalf("unexpected load: frames=%d isStock=%v hasBackup=%v err=%v", len(frames), isStock, hasBackup, err)
	}
	if frames[0].DurationMS != 20 || frames[0].LEDs[3] != 0x180600D1 {
		t.Fatalf("unexpected frame[0]: %+v", frames[0])
	}

	// Refuse writing directly to *_stock.csv
	if _, err := store.Save("led_daily_stock.csv", frames, true); err == nil {
		t.Fatal("expected error overwriting *_stock.csv")
	}

	// Modify led_daily.csv -> must auto-create led_daily_stock.csv with original bytes
	frames[0].LEDs[3] = 0xFF000040
	backedUp, err := store.Save("led_daily.csv", frames, true)
	if err != nil || backedUp != "led_daily_stock.csv" {
		t.Fatalf("save failed or missing backup: backedUp=%q err=%v", backedUp, err)
	}
	stockBytes, err := os.ReadFile(filepath.Join(dir, "led_daily_stock.csv"))
	if err != nil || string(stockBytes) != origLine {
		t.Fatalf("stock backup content mismatch: %q", string(stockBytes))
	}

	// Verify restored stock brings back original pixel
	if err := store.RestoreStock("led_daily.csv"); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	restored, _, hasBackup2, err := store.Load("led_daily.csv")
	if err != nil || !hasBackup2 || restored[0].LEDs[3] != 0x180600D1 {
		t.Fatalf("restore mismatch: %+v hasBackup=%v err=%v", restored, hasBackup2, err)
	}

	// Refuse deleting stock or protected built-in; allow deleting custom
	if err := store.DeleteCustom("led_daily_stock.csv"); err == nil {
		t.Fatal("expected error deleting *_stock.csv")
	}
	if err := store.DeleteCustom("led_daily.csv"); err == nil {
		t.Fatal("expected error deleting built-in led_daily.csv")
	}
	if _, err := store.Save("led_custom_test.csv", frames, true); err != nil {
		t.Fatalf("save custom failed: %v", err)
	}
	if err := store.DeleteCustom("led_custom_test.csv"); err != nil {
		t.Fatalf("delete custom failed: %v", err)
	}

	// Format check
	csvOut := FormatLedCSV(restored)
	if strings.TrimSpace(csvOut) != strings.TrimSpace(origLine) {
		t.Fatalf("format roundtrip mismatch:\ngot:  %q\nwant: %q", csvOut, origLine)
	}
}

func TestLedOneShotHoldsFinalFrameAndRestoreClearsOverride(t *testing.T) {
	dir := t.TempDir()
	store := NewLedStore(dir)
	origLine := "20,00000002,00000002,00000002,180600D1,00000002,00000002,00000002,00000002,00000002,00000002,180600D1,00000002,00000002,00000002\n"
	if err := os.WriteFile(filepath.Join(dir, "led_daily.csv"), []byte(origLine), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "led_daily_stock.csv"), []byte(origLine), 0644); err != nil {
		t.Fatal(err)
	}

	outFile := filepath.Join(dir, "led_out.txt")
	lc := NewLedController(store)
	defer lc.Stop()
	lc.mu.Lock()
	lc.cmdFactory = func() *exec.Cmd {
		return exec.Command("sh", "-c", "cat >> \"$1\"", "sh", outFile)
	}
	lc.mu.Unlock()

	var f1, f2 [14]uint32
	f1[0] = 0x11223344
	f2[0] = 0xAABBCCDD
	start := time.Now()
	lc.mu.Lock()
	lc.playFrames = []LedFrame{
		{DurationMS: 40, LEDs: f1},
		{DurationMS: 140, LEDs: f2},
	}
	lc.playLoop = false
	lc.playIdx = 0
	lc.playNextAt = time.Time{}
	lc.mode = "playing"
	lc.mu.Unlock()

	// Wait for one-shot playback to finish naturally
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		lc.mu.Lock()
		m := lc.mode
		lc.mu.Unlock()
		if m == "idle" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	elapsed := time.Since(start)
	if elapsed < 150*time.Millisecond {
		t.Fatalf("one-shot ended too early (%v); final frame DurationMS=140ms was cut short", elapsed)
	}

	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("failed reading drained LED frames: %v", err)
	}
	var sawF1, sawF2 bool
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		pkt, err := hex.DecodeString(line)
		if err != nil || len(pkt) != 112 {
			continue
		}
		led0 := binary.LittleEndian.Uint32(pkt[56:60])
		if led0 == 0x11223344 {
			sawF1 = true
		}
		if led0 == 0xAABBCCDD {
			sawF2 = true
		}
	}
	if !sawF1 || !sawF2 {
		t.Fatalf("expected both frame 1 and final frame 2 to be delivered (sawF1=%v sawF2=%v)", sawF1, sawF2)
	}

	// Put controller into active hold mode, then call HandleRestore("led_daily.csv") -> must clear override to idle
	lc.mu.Lock()
	lc.mode = "hold"
	lc.activeName = "live-paint"
	lc.autoDim = true
	lc.mu.Unlock()

	rec := httptest.NewRecorder()
	lc.HandleRestore(rec, httptest.NewRequest(http.MethodPost, "/api/leds/restore/led_daily.csv", nil), "led_daily.csv")
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleRestore failed: %d %s", rec.Code, rec.Body.String())
	}
	lc.mu.Lock()
	if lc.mode != "idle" || lc.autoDim {
		lc.mu.Unlock()
		t.Fatalf("expected HandleRestore to clear active override to idle (mode=%q autoDim=%v)", lc.mode, lc.autoDim)
	}
	lc.mu.Unlock()
}
