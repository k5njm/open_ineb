package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex: %v", err)
	}
	return b
}

func TestParsePmuDataLive(t *testing.T) {
	raw := mustHex(t,
		"0102010005000000dc3c000020000000"+
			"eb519a35ea010000f874ad5527eef418"+
			"f874ad5527eef4180100010056398fff"+
			"18000e01000000000000000000000000"+
			"0000000000000000")
	p, ok := ParsePmuData(raw)
	if !ok {
		t.Fatal("ParsePmuData failed")
	}
	if math.Abs(p.BatteryV-14.68) > 0.01 || p.BatteryMA != -113 || p.BatteryPct != 24 || p.PackTempC != 27.0 {
		t.Fatalf("unexpected PMU: %+v", p)
	}
}

func TestParseCameraStatusLive(t *testing.T) {
	raw := mustHex(t,
		"0100000000000000c228000038000000"+
			"b72f65cfeb0100000000000000000000"+
			"0000000000000000000001040000000f"+
			"70086400000000000010000c3c00c003"+
			"d0023c00a00f010e0a09330000000a02"+
			"ff000000170100000500050000020000")
	c, ok := ParseCameraStatus(raw)
	if !ok {
		t.Fatal("ParseCameraStatus failed")
	}
	if c.VtWidth != 960 || c.VtHeight != 720 || c.CamEIS != 1 || c.CamLux != 279 {
		t.Fatalf("unexpected camera status: %+v", c)
	}
}

func TestParseTrackingTargetsLive(t *testing.T) {
	raw := make([]byte, 168)
	copy(raw[0x2c:], mustHex(t, "01000000000000003e001b3f405f0a3fd09a323f5e8c5c3f00100000"))
	res, ok := ParseTrackingTargets(raw)
	if !ok || res.Count != 1 {
		t.Fatalf("unexpected targets: %+v ok=%v", res, ok)
	}
	if math.Abs(res.Targets[0].CX-0.6055) > 0.002 || res.Targets[0].State != "Detected" {
		t.Fatalf("unexpected target[0]: %+v", res.Targets[0])
	}
}

func TestParseCameraIMULive(t *testing.T) {
	raw := mustHex(t,
		"010201009e0700000000000048000000"+
			"8c5006dd5f0200006f7319fd9ceef418"+
			"6f7319fd9ceef4180100000000000000"+
			"986d02dd5f0200000500e0ff13f8ffff"+
			"1500ecfffc8b953ef1ed033d9d511b41"+
			"0906763c70ab9bb9663e14bbd17a613c"+
			"66ae48bc8f2fc23e8dd36c3f00000000")
	imu, ok := ParseCameraIMU(raw)
	if !ok {
		t.Fatal("ParseCameraIMU failed")
	}
	if math.Abs(imu.Accel[2]-9.707) > 0.02 || math.Abs(imu.YawDeg-44.5) > 2.0 {
		t.Fatalf("unexpected camera imu: %+v", imu)
	}
}

func TestBuildCtrlCmdPacket(t *testing.T) {
	pkt := BuildCtrlCmdPacket(7, 589787754192, 1798339200000000000, CtrlCmdInput{
		VelX: 0.5, VelY: -0.2, YawRate: 0.4, Height: 0.30, TargetState: 3, LocoProfile: 0,
	})
	if len(pkt) != 144 {
		t.Fatalf("expected 144 bytes, got %d", len(pkt))
	}
	if binary.LittleEndian.Uint32(pkt[4:8]) != 0x00000309 {
		t.Fatalf("source_id mismatch: 0x%x", binary.LittleEndian.Uint32(pkt[4:8]))
	}
	if binary.LittleEndian.Uint32(pkt[8:12]) != 7 {
		t.Fatalf("seq mismatch: %d", binary.LittleEndian.Uint32(pkt[8:12]))
	}
	if binary.LittleEndian.Uint64(pkt[16:24]) != 589787754192 || binary.LittleEndian.Uint64(pkt[0x78:0x80]) != 589787754192 {
		t.Fatalf("monotonic ts mismatch at 0x10 / 0x78")
	}
	if binary.LittleEndian.Uint64(pkt[24:32]) != 1798339200000000000 {
		t.Fatalf("realtime ts mismatch at 0x18")
	}
	if pkt[0x2d] != 0 {
		t.Fatalf("expected horizontal_frame=0, got %d", pkt[0x2d])
	}
	if math.Abs(float64(rdF32(pkt, 0x30))-0.5) > 1e-5 {
		t.Fatalf("vel_x mismatch")
	}
	if math.Abs(float64(rdF32(pkt, 0x5c))-0.30) > 1e-5 {
		t.Fatalf("height mismatch")
	}
	if pkt[0x68] != 0 || pkt[0x6a] != 3 {
		t.Fatalf("profile/state mismatch: %d %d", pkt[0x68], pkt[0x6a])
	}
}

func TestPackRcJoystickMatchesLiveStockCaptures(t *testing.T) {
	// Exact stock neutral standing word from sortie_0046: 0x00820fbefa1f43e8
	stand := PackRcJoystickWord(CtrlCmdInput{Height: 0.337, LocoProfile: 2, TargetState: 3})
	if stand != 0x00820fbefa1f43e8 {
		t.Fatalf("stand word=0x%016x want 0x00820fbefa1f43e8", stand)
	}
	// Exact stock neutral sitting/locked word from sortie_0048: 0x08820fbefa1f43e8
	sit := PackRcJoystickWord(CtrlCmdInput{Height: 0.337, LocoProfile: 2, TargetState: 0})
	if sit != 0x08820fbefa1f43e8 {
		t.Fatalf("sit word=0x%016x want 0x08820fbefa1f43e8", sit)
	}
	// Verify full-forward + full-left-yaw signs & 56-byte wire frame
	pkt := BuildRcJoystickPacket(9, 1111, 2222, CtrlCmdInput{
		VelX: 1.0, YawRate: 1.0, Height: 0.337, LocoProfile: 1, TargetState: 3,
	})
	if len(pkt) != 56 {
		t.Fatalf("expected 56-byte /cmd/rc/joystick packet, got %d", len(pkt))
	}
	w := binary.LittleEndian.Uint64(pkt[48:56])
	ch0 := w & 0x7ff
	ch1 := (w >> 11) & 0x7ff
	if ch0 != 2000 || ch1 != 0 {
		t.Fatalf("expected ch0=2000 (fwd) ch1=0 (left +yaw), got ch0=%d ch1=%d", ch0, ch1)
	}
}

func TestRemoteControllerDefaultsActiveStandState(t *testing.T) {
	rc := NewRemoteController()
	defer rc.Stop()
	if rc.curCmd.TargetState != 3 {
		t.Fatalf("expected default TargetState=3 (Active/Stand), got %d", rc.curCmd.TargetState)
	}
}

func TestDecodeTopicEnvelopeAndJPEG(t *testing.T) {
	topic := "/data/pnl/debug_rect_small_l"
	payload := append([]byte{0x01, 0x02, 0x03}, []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10}...)
	var env []byte
	env = append(env, 0x0a)
	env = binary.AppendUvarint(env, uint64(len(topic)))
	env = append(env, topic...)
	env = append(env, 0x12)
	env = binary.AppendUvarint(env, uint64(len(payload)))
	env = append(env, payload...)

	gotTopic, gotPayload := decodeTopicEnvelope(env)
	if gotTopic != topic || len(gotPayload) != len(payload) {
		t.Fatalf("envelope decode failed: topic=%q len=%d", gotTopic, len(gotPayload))
	}
	jpg := ExtractEmbeddedJPEG(gotPayload)
	if len(jpg) != 6 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		t.Fatalf("embedded jpeg extraction failed: %x", jpg)
	}
}

func TestDecodeTopicEnvelopeCorruptBit63VarintDoesNotPanic(t *testing.T) {
	// Field 1 (wire type 2) with length having bit 63 set (would become negative when cast to int)
	var corrupt []byte
	corrupt = append(corrupt, 0x0a)
	corrupt = binary.AppendUvarint(corrupt, uint64(math.MaxUint64))
	corrupt = append(corrupt, "trailing"...)

	topic, payload := decodeTopicEnvelope(corrupt)
	if topic != "" || payload != nil {
		t.Fatalf("expected empty return on corrupt varint, got topic=%q payload=%x", topic, payload)
	}

	// Truncated fixed64 / fixed32 wire types should also return safely
	decodeTopicEnvelope([]byte{(1 << 3) | 1, 0x01, 0x02})
	decodeTopicEnvelope([]byte{(1 << 3) | 5, 0x01})
}

func TestSortieDownloadTarGzSkipsSymlinks(t *testing.T) {
	origRoot := blackboxLogRoot
	tmpRoot := t.TempDir()
	blackboxLogRoot = tmpRoot
	t.Cleanup(func() { blackboxLogRoot = origRoot })

	sortieDir := filepath.Join(tmpRoot, "sortie_0099")
	if err := os.MkdirAll(filepath.Join(sortieDir, "hms"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sortieDir, "a_first.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(sortieDir, "a_first.txt"), filepath.Join(sortieDir, "b_link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sortieDir, "hms", "z_after.log"), []byte("world-after-symlink"), 0644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/sorties/sortie_0099/download", nil)
	handleSortieDownloadTarGz(rec, req, "sortie_0099")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	gr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("invalid gzip output: %v", err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	got := make(map[string]string)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar truncated or corrupt: %v", err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("tar read error for %s: %v", hdr.Name, err)
		}
		got[hdr.Name] = string(data)
	}
	if got["sortie_0099/a_first.txt"] != "hello" || got["sortie_0099/hms/z_after.log"] != "world-after-symlink" {
		t.Fatalf("missing regular files in tar: %+v", got)
	}
	if _, hasLink := got["sortie_0099/b_link.txt"]; hasLink {
		t.Fatal("expected symlink to be skipped in tar")
	}
}
