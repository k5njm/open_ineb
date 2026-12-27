package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"syscall"
	"time"
	"unsafe"
)

var bodyStates = map[uint8]string{
	0: "Released",
	1: "Standing",
	2: "Balancing",
	3: "Walking",
	4: "Crouched",
	5: "Recovering",
	6: "Fault",
}

var targetStates = map[uint8]string{
	0: "Detected",
	1: "Locked",
	2: "Lost",
	3: "Occluded",
}

var gestureLabels = map[uint32]string{
	0:    "None",
	101:  "Palm / Wave",
	102:  "Thumbs Up",
	103:  "OK",
	104:  "Thumb Left",
	105:  "Thumb Right",
	107:  "Victory",
	110:  "Fist",
	117:  "Grab",
	1090: "Open Palm",
	1091: "Stop Palm",
}

type PmuData struct {
	BatteryV   float64 `json:"battery_v"`
	BatteryMA  int     `json:"battery_ma"`
	BatteryPct int     `json:"battery_pct"`
	PackTempC  float64 `json:"pack_temp_c"`
}

type CameraStatus struct {
	CamEIS   int `json:"cam_eis"`
	CamLux   int `json:"cam_lux"`
	VtWidth  int `json:"vt_width"`
	VtHeight int `json:"vt_height"`
	VtFPS    int `json:"vt_fps"`
	VtKbps   int `json:"vt_kbps"`
}

type ImuObs struct {
	TsNS     uint64     `json:"ts_ns"`
	Valid    bool       `json:"valid"`
	Gyro     [3]float64 `json:"gyro"`
	Accel    [3]float64 `json:"accel"`
	Grav     [3]float64 `json:"grav"`
	RollDeg  float64    `json:"roll_deg"`
	PitchDeg float64    `json:"pitch_deg"`
	YawDeg   float64    `json:"yaw_deg"`
}

type ControlStatus struct {
	TimestampNS   uint64  `json:"timestamp_ns"`
	StateID       uint8   `json:"state_id"`
	State         string  `json:"state"`
	FaultCode     uint8   `json:"fault_code"`
	ActiveProfile uint8   `json:"active_profile"`
	ActivePolicy  uint8   `json:"active_policy"`
	JumpFlag      uint8   `json:"jump_flag"`
	VelX          float64 `json:"vel_x"`
	VelY          float64 `json:"vel_y"`
	YawRateDPS    float64 `json:"yaw_rate_dps"`
	RollDeg       float64 `json:"roll_deg"`
	PitchDeg      float64 `json:"pitch_deg"`
	YawDeg        float64 `json:"yaw_deg"`
	HeightM       float64 `json:"height_m"`
	OdometryM     float64 `json:"odometry_m"`
	BodyIMU       ImuObs  `json:"body_imu"`
	GimbalIMU     ImuObs  `json:"gimbal_imu"`
}

type CameraIMU struct {
	TimestampNS uint64     `json:"timestamp_ns"`
	Accel       [3]float64 `json:"accel"`
	Gyro        [3]float64 `json:"gyro"`
	QXYZW       [4]float64 `json:"q_xyzw"`
	RollDeg     float64    `json:"roll_deg"`
	PitchDeg    float64    `json:"pitch_deg"`
	YawDeg      float64    `json:"yaw_deg"`
}

type RobotPose struct {
	TimestampNS uint64     `json:"timestamp_ns"`
	State       uint32     `json:"state"`
	PosXYZ      [3]float64 `json:"pos_xyz"`
	VelXYZ      [3]float64 `json:"vel_xyz"`
	RollDeg     float64    `json:"roll_deg"`
	PitchDeg    float64    `json:"pitch_deg"`
	YawDeg      float64    `json:"yaw_deg"`
}

type TrackingTarget struct {
	ID      uint32  `json:"id"`
	CX      float64 `json:"cx"`
	CY      float64 `json:"cy"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
	State   string  `json:"state"`
	StateID uint8   `json:"state_id"`
	Flags   uint8   `json:"flags"`
}

type TrackingTargets struct {
	Count   int              `json:"count"`
	Targets []TrackingTarget `json:"targets"`
}

type PersonKeypoints struct {
	TimestampNS uint64       `json:"timestamp_ns"`
	State       uint8        `json:"state"`
	TrackingID  uint8        `json:"tracking_id"`
	TargetType  uint8        `json:"target_type"`
	BBoxXYWH    [4]float64   `json:"bbox_xywh"`
	Keypoints   [][3]float64 `json:"keypoints"`
	ImageW      uint16       `json:"image_w"`
	ImageH      uint16       `json:"image_h"`
}

type TargetGesture struct {
	TimestampNS       uint64       `json:"timestamp_ns"`
	State             uint8        `json:"state"`
	TrackingID        uint8        `json:"tracking_id"`
	MotionValid       bool         `json:"motion_valid"`
	EventValid        bool         `json:"event_valid"`
	MotionID          uint32       `json:"motion_id"`
	RawMotionID       uint32       `json:"raw_motion_id"`
	StableMotionID    uint32       `json:"stable_motion_id"`
	Label             string       `json:"label"`
	Confidence        float64      `json:"confidence"`
	TargetBBoxXYWH    [4]float64   `json:"target_bbox_xywh"`
	LeftHandDetected  bool         `json:"left_hand_detected"`
	RightHandDetected bool         `json:"right_hand_detected"`
	LeftRoiXYWH       []float64    `json:"left_roi_xywh,omitempty"`
	RightRoiXYWH      []float64    `json:"right_roi_xywh,omitempty"`
	LeftHand21        [][3]float64 `json:"left_hand21,omitempty"`
	RightHand21       [][3]float64 `json:"right_hand21,omitempty"`
}

type DepthFrame struct {
	Width   int      `json:"width"`
	Height  int      `json:"height"`
	ScaleM  float64  `json:"scale_m"`
	MinM    float64  `json:"min_m"`
	CenterM float64  `json:"center_m"`
	MedianM float64  `json:"median_m"`
	MaxM    float64  `json:"max_m"`
	Raw     []uint16 `json:"-"`
}

type FrontH265Meta struct {
	Seq    uint64
	PtsNS  uint64
	Width  int
	Height int
	NAL    []byte
}

type StereoImageMeta struct {
	Size     int
	PhysAddr uint64
	Width    int
	Height   int
	Seq      uint64
	PtsNS    uint64
}

func radToDeg(r float64) float64 {
	return roundN(r*180.0/math.Pi, 2)
}

func quatToEulerDeg(qx, qy, qz, qw float64) (roll, pitch, yaw float64) {
	sinr := 2.0 * (qw*qx + qy*qz)
	cosr := 1.0 - 2.0*(qx*qx+qy*qy)
	r := math.Atan2(sinr, cosr)

	sinp := 2.0 * (qw*qy - qz*qx)
	if sinp > 1 {
		sinp = 1
	} else if sinp < -1 {
		sinp = -1
	}
	p := math.Asin(sinp)

	siny := 2.0 * (qw*qz + qx*qy)
	cosy := 1.0 - 2.0*(qy*qy+qz*qz)
	y := math.Atan2(siny, cosy)
	return radToDeg(r), radToDeg(p), radToDeg(y)
}

func ParseFrontH265(p []byte) (*FrontH265Meta, bool) {
	if len(p) < 0x44 {
		return nil, false
	}
	nlen := int(binary.LittleEndian.Uint32(p[0x30:0x34]))
	if nlen <= 0 || 0x40+nlen > len(p) {
		return nil, false
	}
	w := int(binary.LittleEndian.Uint16(p[0x34:0x36]))
	h := int(binary.LittleEndian.Uint16(p[0x36:0x38]))
	if w == 0 || h == 0 {
		w, h = 960, 720
	}
	return &FrontH265Meta{
		Seq:    binary.LittleEndian.Uint64(p[0x08:0x10]),
		PtsNS:  binary.LittleEndian.Uint64(p[0x10:0x18]),
		Width:  w,
		Height: h,
		NAL:    p[0x40 : 0x40+nlen],
	}, true
}

func isAnnexBStart(b []byte) bool {
	if len(b) >= 4 && b[0] == 0 && b[1] == 0 && b[2] == 0 && b[3] == 1 {
		return true
	}
	if len(b) >= 3 && b[0] == 0 && b[1] == 0 && b[2] == 1 {
		return true
	}
	return false
}

// ParseMainImageStream parses /dev/shm/md_bus_v2__data_main_image__stream (60 fps FPV HEVC ring).
// Live-verified layout: u32 payload_len at offset 82 (0x52), raw HEVC Annex-B starts at len(p)-payload_len.
func ParseMainImageStream(p []byte) (*FrontH265Meta, bool) {
	if len(p) < 92 {
		return nil, false
	}
	s82 := int(binary.LittleEndian.Uint32(p[82:86]))
	nalOff := -1
	if s82 >= 5 && s82 < len(p) {
		cand := len(p) - s82
		if isAnnexBStart(p[cand:]) {
			nalOff = cand
		}
	}
	if nalOff < 0 {
		// Defensive fallback: scan header window [64..min(len-5, 512)] for Annex-B start code
		lim := len(p) - 5
		if lim > 512 {
			lim = 512
		}
		for i := 64; i <= lim; i++ {
			if p[i] == 0 && p[i+1] == 0 && p[i+2] == 0 && p[i+3] == 1 {
				b := p[i+4]
				nt := (b >> 1) & 0x3f
				if (b&0x80) == 0 && nt <= 40 {
					nalOff = i
					break
				}
			}
		}
	}
	if nalOff < 0 || nalOff >= len(p)-4 {
		return nil, false
	}
	// MRF1 header ("MRF1" at +0x00): u32 frame seq at +0x0c, u64 hardware pts_ns at +0x2a
	var seq, ptsNS uint64
	if p[0] == 'M' && p[1] == 'R' && p[2] == 'F' && p[3] == '1' && len(p) >= 0x32 {
		seq = uint64(binary.LittleEndian.Uint32(p[0x0c:0x10]))
		ptsNS = binary.LittleEndian.Uint64(p[0x2a:0x32])
	} else {
		seq = uint64(binary.LittleEndian.Uint32(p[4:8]))
		ptsNS = binary.LittleEndian.Uint64(p[16:24])
	}
	return &FrontH265Meta{
		Seq:    seq,
		PtsNS:  ptsNS,
		Width:  960,
		Height: 720,
		NAL:    p[nalOff:],
	}, true
}

// HevcNalInfo inspects an Annex-B HEVC access unit and reports whether it contains
// an IRAP keyframe slice (IDR_W_RADL=19, IDR_N_LP=20, CRA=21) and/or parameter sets (VPS=32/SPS=33/PPS=34).
func HevcNalInfo(nal []byte) (hasIRAP bool, hasParamSets bool) {
	n := len(nal)
	i := 0
	for i+3 < n {
		scLen := 0
		if nal[i] == 0 && nal[i+1] == 0 {
			if nal[i+2] == 1 {
				scLen = 3
			} else if i+4 < n && nal[i+2] == 0 && nal[i+3] == 1 {
				scLen = 4
			}
		}
		if scLen == 0 {
			i++
			continue
		}
		hdrIdx := i + scLen
		if hdrIdx >= n {
			break
		}
		nalType := (nal[hdrIdx] >> 1) & 0x3f
		switch nalType {
		case 19, 20, 21:
			hasIRAP = true
		case 32, 33, 34:
			hasParamSets = true
		}
		if hasIRAP && hasParamSets {
			return true, true
		}
		i = hdrIdx + 1
	}
	return hasIRAP, hasParamSets
}

// IsHevcKeyFrame returns true if nal contains an HEVC IDR/CRA random-access picture.
func IsHevcKeyFrame(nal []byte) bool {
	hasIRAP, _ := HevcNalInfo(nal)
	return hasIRAP
}

// ExtractHevcParamSets returns concatenated Annex-B VPS(32)/SPS(33)/PPS(34) NALUs from nal, or nil if none.
func ExtractHevcParamSets(nal []byte) []byte {
	type span struct{ start, end int }
	var starts []int
	n := len(nal)
	for i := 0; i+3 < n; {
		if nal[i] == 0 && nal[i+1] == 0 {
			if nal[i+2] == 1 {
				starts = append(starts, i)
				i += 3
				continue
			}
			if i+4 < n && nal[i+2] == 0 && nal[i+3] == 1 {
				starts = append(starts, i)
				i += 4
				continue
			}
		}
		i++
	}
	if len(starts) == 0 {
		return nil
	}
	var out []byte
	for idx, s := range starts {
		end := n
		if idx+1 < len(starts) {
			end = starts[idx+1]
		}
		hdrIdx := s + 3
		if s+3 < n && nal[s+2] == 0 && nal[s+3] == 1 {
			hdrIdx = s + 4
		}
		if hdrIdx >= end {
			continue
		}
		nalType := (nal[hdrIdx] >> 1) & 0x3f
		if nalType == 32 || nalType == 33 || nalType == 34 {
			out = append(out, nal[s:end]...)
		}
	}
	return out
}

func ParseStereoImageMeta(p []byte) (*StereoImageMeta, bool) {
	if len(p) < 0x90 {
		return nil, false
	}
	sz := int(binary.LittleEndian.Uint32(p[0x38:0x3c]))
	phys := binary.LittleEndian.Uint64(p[0x58:0x60])
	w := int(binary.LittleEndian.Uint16(p[0x78:0x7a]))
	h := int(binary.LittleEndian.Uint16(p[0x7a:0x7c]))
	if sz <= 0 || phys == 0 || w <= 0 || h <= 0 || sz > 640*480*2 {
		return nil, false
	}
	return &StereoImageMeta{
		Size:     sz,
		PhysAddr: phys,
		Width:    w,
		Height:   h,
		Seq:      binary.LittleEndian.Uint64(p[0x80:0x88]),
		PtsNS:    binary.LittleEndian.Uint64(p[0x88:0x90]),
	}, true
}

func ParsePmuData(p []byte) (*PmuData, bool) {
	if len(p) < 0x34 {
		return nil, false
	}
	mv := binary.LittleEndian.Uint16(p[0x2c:0x2e])
	ma := int16(binary.LittleEndian.Uint16(p[0x2e:0x30]))
	pct := p[0x30]
	deciC := binary.LittleEndian.Uint16(p[0x32:0x34])
	return &PmuData{
		BatteryV:   roundN(float64(mv)/1000.0, 2),
		BatteryMA:  int(ma),
		BatteryPct: int(pct),
		PackTempC:  roundN(float64(deciC)/10.0, 1),
	}, true
}

func ParseCameraStatus(p []byte) (*CameraStatus, bool) {
	if len(p) < 0x58 {
		return nil, false
	}
	return &CameraStatus{
		VtWidth:  int(binary.LittleEndian.Uint16(p[0x3e:0x40])),
		VtHeight: int(binary.LittleEndian.Uint16(p[0x40:0x42])),
		VtFPS:    int(binary.LittleEndian.Uint16(p[0x42:0x44])),
		VtKbps:   int(binary.LittleEndian.Uint16(p[0x44:0x46])),
		CamEIS:   int(p[0x46]),
		CamLux:   int(binary.LittleEndian.Uint32(p[0x54:0x58])),
	}, true
}

func parseImuObs(p []byte, off int) ImuObs {
	ts := binary.LittleEndian.Uint64(p[off : off+8])
	o := off + 8
	obs := ImuObs{
		TsNS: ts,
		Gyro: [3]float64{
			roundN(float64(rdF32(p, o)), 4),
			roundN(float64(rdF32(p, o+4)), 4),
			roundN(float64(rdF32(p, o+8)), 4),
		},
		Accel: [3]float64{
			roundN(float64(rdF32(p, o+12)), 3),
			roundN(float64(rdF32(p, o+16)), 3),
			roundN(float64(rdF32(p, o+20)), 3),
		},
		Grav: [3]float64{
			roundN(float64(rdF32(p, o+24)), 4),
			roundN(float64(rdF32(p, o+28)), 4),
			roundN(float64(rdF32(p, o+32)), 4),
		},
		RollDeg:  radToDeg(float64(rdF32(p, o+36))),
		PitchDeg: radToDeg(float64(rdF32(p, o+40))),
		YawDeg:   radToDeg(float64(rdF32(p, o+44))),
		Valid:    binary.LittleEndian.Uint32(p[o+48:o+52]) != 0,
	}
	return obs
}

func ParseControlStatus(p []byte) (*ControlStatus, bool) {
	if len(p) < 0xe8 {
		return nil, false
	}
	st := p[0x38]
	stName, ok := bodyStates[st]
	if !ok {
		stName = fmt.Sprintf("State(%d)", st)
	}
	return &ControlStatus{
		TimestampNS:   binary.LittleEndian.Uint64(p[0x30:0x38]),
		StateID:       st,
		State:         stName,
		FaultCode:     p[0x39],
		ActiveProfile: p[0x3a],
		JumpFlag:      p[0x3c],
		ActivePolicy:  p[0x3d],
		VelX:          roundN(float64(rdF32(p, 0x40)), 3),
		VelY:          roundN(float64(rdF32(p, 0x44)), 3),
		YawRateDPS:    radToDeg(float64(rdF32(p, 0x48))),
		PitchDeg:      radToDeg(float64(rdF32(p, 0x4c))),
		RollDeg:       radToDeg(float64(rdF32(p, 0x50))),
		YawDeg:        radToDeg(float64(rdF32(p, 0x54))),
		HeightM:       roundN(float64(rdF32(p, 0x58)), 3),
		OdometryM:     roundN(float64(rdF32(p, 0x5c)), 2),
		BodyIMU:       parseImuObs(p, 0x68),
		GimbalIMU:     parseImuObs(p, 0xa8),
	}, true
}

func ParseCameraIMU(p []byte) (*CameraIMU, bool) {
	if len(p) < 0x6c {
		return nil, false
	}
	qx, qy, qz, qw := float64(rdF32(p, 0x5c)), float64(rdF32(p, 0x60)), float64(rdF32(p, 0x64)), float64(rdF32(p, 0x68))
	r, pi, y := quatToEulerDeg(qx, qy, qz, qw)
	return &CameraIMU{
		TimestampNS: binary.LittleEndian.Uint64(p[0x30:0x38]),
		Accel:       [3]float64{roundN(float64(rdF32(p, 0x44)), 3), roundN(float64(rdF32(p, 0x48)), 3), roundN(float64(rdF32(p, 0x4c)), 3)},
		Gyro:        [3]float64{roundN(float64(rdF32(p, 0x50)), 4), roundN(float64(rdF32(p, 0x54)), 4), roundN(float64(rdF32(p, 0x58)), 4)},
		QXYZW:       [4]float64{roundN(qx, 4), roundN(qy, 4), roundN(qz, 4), roundN(qw, 4)},
		RollDeg:     r,
		PitchDeg:    pi,
		YawDeg:      y,
	}, true
}

func ParseRobotPose(p []byte) (*RobotPose, bool) {
	if len(p) < 0x98 {
		return nil, false
	}
	qx, qy, qz, qw := rdF64(p, 0x30), rdF64(p, 0x38), rdF64(p, 0x40), rdF64(p, 0x48)
	r, pi, y := quatToEulerDeg(qx, qy, qz, qw)
	return &RobotPose{
		TimestampNS: binary.LittleEndian.Uint64(p[0x90:0x98]),
		State:       binary.LittleEndian.Uint32(p[0x80:0x84]),
		PosXYZ:      [3]float64{roundN(rdF64(p, 0x50), 3), roundN(rdF64(p, 0x58), 3), roundN(rdF64(p, 0x60), 3)},
		VelXYZ:      [3]float64{roundN(float64(rdF32(p, 0x68)), 3), roundN(float64(rdF32(p, 0x6c)), 3), roundN(float64(rdF32(p, 0x70)), 3)},
		RollDeg:     r,
		PitchDeg:    pi,
		YawDeg:      y,
	}, true
}

func ParseTrackingTargets(p []byte) (*TrackingTargets, bool) {
	if len(p) < 0x30 {
		return nil, false
	}
	cnt := int(binary.LittleEndian.Uint32(p[0x2c:0x30]))
	if cnt > 5 {
		cnt = 5
	}
	out := make([]TrackingTarget, 0, cnt)
	for i := 0; i < cnt; i++ {
		off := 0x30 + i*24
		if off+24 > len(p) {
			break
		}
		cx, cy, w, h := float64(rdF32(p, off+4)), float64(rdF32(p, off+8)), float64(rdF32(p, off+12)), float64(rdF32(p, off+16))
		if math.IsNaN(cx) || math.IsNaN(cy) || math.IsNaN(w) || math.IsNaN(h) {
			continue
		}
		st := p[off+20]
		stName := targetStates[st]
		if stName == "" {
			stName = fmt.Sprintf("%d", st)
		}
		out = append(out, TrackingTarget{
			ID:      binary.LittleEndian.Uint32(p[off : off+4]),
			CX:      roundN(cx, 4),
			CY:      roundN(cy, 4),
			W:       roundN(w, 4),
			H:       roundN(h, 4),
			State:   stName,
			StateID: st,
			Flags:   p[off+21],
		})
	}
	return &TrackingTargets{Count: len(out), Targets: out}, true
}

func ParsePersonKeypoints(p []byte) (*PersonKeypoints, bool) {
	if len(p) < 304 {
		return nil, false
	}
	kpCnt := int(p[0x3b])
	if kpCnt > 17 {
		kpCnt = 17
	}
	imgW := binary.LittleEndian.Uint16(p[0x118:0x11a])
	imgH := binary.LittleEndian.Uint16(p[0x11a:0x11c])
	bbox := [4]float64{float64(rdF32(p, 0x3c)), float64(rdF32(p, 0x40)), float64(rdF32(p, 0x44)), float64(rdF32(p, 0x48))}
	if imgW > 0 && imgH > 0 && (bbox[0] > 1.5 || bbox[1] > 1.5 || bbox[2] > 1.5 || bbox[3] > 1.5) {
		bbox[0] /= float64(imgW)
		bbox[1] /= float64(imgH)
		bbox[2] /= float64(imgW)
		bbox[3] /= float64(imgH)
	}
	for i := range bbox {
		bbox[i] = roundN(bbox[i], 4)
	}
	kps := make([][3]float64, 0, kpCnt)
	for i := 0; i < kpCnt; i++ {
		off := 0x4c + i*12
		x, y, c := float64(rdF32(p, off)), float64(rdF32(p, off+4)), float64(rdF32(p, off+8))
		if imgW > 0 && imgH > 0 && (x > 1.5 || y > 1.5) {
			x /= float64(imgW)
			y /= float64(imgH)
		}
		kps = append(kps, [3]float64{roundN(x, 4), roundN(y, 4), roundN(c, 3)})
	}
	return &PersonKeypoints{
		TimestampNS: binary.LittleEndian.Uint64(p[0x30:0x38]),
		State:       p[0x38],
		TrackingID:  p[0x39],
		TargetType:  p[0x3a],
		BBoxXYWH:    bbox,
		Keypoints:   kps,
		ImageW:      imgW,
		ImageH:      imgH,
	}, true
}

func ParseTargetGesture(p []byte) (*TargetGesture, bool) {
	if len(p) < 656 {
		return nil, false
	}
	motID := binary.LittleEndian.Uint32(p[0x3c:0x40])
	conf := float64(rdF32(p, 0x40))
	lhDet, rhDet, lh21Det, rh21Det := p[0x58] != 0, p[0x59] != 0, p[0x5a] != 0, p[0x5b] != 0
	rawID := binary.LittleEndian.Uint32(p[0x278:0x27c])
	stableID := binary.LittleEndian.Uint32(p[0x27c:0x280])
	effID := motID
	if stableID != 0 {
		effID = stableID
	}
	lbl := gestureLabels[effID]
	if lbl == "" {
		lbl = fmt.Sprintf("Gesture(%d)", effID)
	}
	g := &TargetGesture{
		TimestampNS:       binary.LittleEndian.Uint64(p[0x30:0x38]),
		State:             p[0x38],
		TrackingID:        p[0x39],
		MotionValid:       p[0x3b] != 0,
		EventValid:        p[0x277] != 0,
		MotionID:          motID,
		RawMotionID:       rawID,
		StableMotionID:    stableID,
		Label:             lbl,
		Confidence:        roundN(conf, 3),
		TargetBBoxXYWH:    [4]float64{roundN(float64(rdF32(p, 0x44)), 4), roundN(float64(rdF32(p, 0x48)), 4), roundN(float64(rdF32(p, 0x4c)), 4), roundN(float64(rdF32(p, 0x50)), 4)},
		LeftHandDetected:  lhDet,
		RightHandDetected: rhDet,
	}
	if lhDet {
		g.LeftRoiXYWH = []float64{roundN(float64(rdF32(p, 0x5c)), 4), roundN(float64(rdF32(p, 0x60)), 4), roundN(float64(rdF32(p, 0x64)), 4), roundN(float64(rdF32(p, 0x68)), 4)}
	}
	if rhDet {
		g.RightRoiXYWH = []float64{roundN(float64(rdF32(p, 0x6c)), 4), roundN(float64(rdF32(p, 0x70)), 4), roundN(float64(rdF32(p, 0x74)), 4), roundN(float64(rdF32(p, 0x78)), 4)}
	}
	unpack21 := func(off int) [][3]float64 {
		pts := make([][3]float64, 21)
		for i := 0; i < 21; i++ {
			o := off + i*12
			pts[i] = [3]float64{roundN(float64(rdF32(p, o)), 4), roundN(float64(rdF32(p, o+4)), 4), roundN(float64(rdF32(p, o+8)), 3)}
		}
		return pts
	}
	if lh21Det {
		g.LeftHand21 = unpack21(0x7c)
	}
	if rh21Det {
		g.RightHand21 = unpack21(0x178)
	}
	return g, true
}

func ParseDepthFrame(p []byte) (*DepthFrame, bool) {
	if len(p) < 0x74+80*60*2 {
		return nil, false
	}
	scaleM := float64(rdF32(p, 0x5c))
	if scaleM < 0.5 || scaleM > 100.0 || math.IsNaN(scaleM) {
		scaleM = 16.0
	}
	w := int(binary.LittleEndian.Uint16(p[0x60:0x62]))
	h := int(binary.LittleEndian.Uint16(p[0x62:0x64]))
	if w != 80 || h != 60 {
		// /data/log/vae_data in older V26.09 logs may have slightly different header; scan fallback
		return nil, false
	}
	raw := make([]uint16, w*h)
	dMin := 1e9
	dMax := 0.0
	var centerSum float64
	var centerN int
	var sum float64
	var validN int
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			v := binary.LittleEndian.Uint16(p[0x74+idx*2 : 0x74+idx*2+2])
			raw[idx] = v
			if v > 0 {
				dm := (float64(v) / 65535.0) * scaleM
				if dm < dMin {
					dMin = dm
				}
				if dm > dMax {
					dMax = dm
				}
				sum += dm
				validN++
				if y >= h/2-3 && y <= h/2+3 && x >= w/2-3 && x <= w/2+3 {
					centerSum += dm
					centerN++
				}
			}
		}
	}
	if validN == 0 {
		dMin = 0
	}
	med := 0.0
	if validN > 0 {
		med = sum / float64(validN)
	}
	cen := 0.0
	if centerN > 0 {
		cen = centerSum / float64(centerN)
	}
	return &DepthFrame{
		Width:   w,
		Height:  h,
		ScaleM:  roundN(scaleM, 1),
		MinM:    roundN(dMin, 2),
		CenterM: roundN(cen, 2),
		MedianM: roundN(med, 2),
		MaxM:    roundN(dMax, 2),
		Raw:     raw,
	}, true
}

// ExtractEmbeddedJPEG pulls a JPEG frame out of /data/pnl/debug_rect_small_l payloads.
func ExtractEmbeddedJPEG(p []byte) []byte {
	for i := 0; i+3 < len(p); i++ {
		if p[i] == 0xff && p[i+1] == 0xd8 && p[i+2] == 0xff {
			return p[i:]
		}
	}
	return nil
}

// BuildCtrlCmdPacket builds a stock-compatible 144-byte /cmd/control/ctrl_cmd C struct payload.
type CtrlCmdInput struct {
	VelX        float32 `json:"vel_x"`
	VelY        float32 `json:"vel_y"`
	YawRate     float32 `json:"yaw_rate"`
	GimbalYaw   float32 `json:"gimbal_yaw"`
	GimbalPitch float32 `json:"gimbal_pitch"`
	Height      float32 `json:"height"`
	PitchAngle  float32 `json:"pitch_angle"`
	RollAngle   float32 `json:"roll_angle"`
	LocoProfile uint8   `json:"loco_profile"` // b54..55 max_speed: 0=soft, 1=standard, 2=sport
	NavFlag     uint8   `json:"nav_flag"`     // b56..57 nav_flag:  0=off, 1=obstacle_avoidance, 2=auto_jump
	ActionTrig  uint8   `json:"action_trigger"`
	JumpMode    uint8   `json:"jump_mode"` // b62: 1=standing long jump (<0.1 m/s), 0=normal jump
	TargetState uint8   `json:"target_state"`
	PauseFlag   bool    `json:"pause_flag"`
	JumpHeight  float32 `json:"jump_height"`
	JumpDist    float32 `json:"jump_distance"`
}

// ClockMonotonicNS returns Linux CLOCK_MONOTONIC_RAW nanoseconds (matching md_function_v2
// clock_gettime(4) timestamps on Beni).
func ClockMonotonicNS() uint64 {
	var ts syscall.Timespec
	const clockMonotonicRaw = 4
	_, _, errno := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, uintptr(clockMonotonicRaw), uintptr(unsafe.Pointer(&ts)), 0)
	if errno != 0 {
		return uint64(time.Now().UnixNano())
	}
	return uint64(ts.Sec)*1_000_000_000 + uint64(ts.Nsec)
}

func clampF64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// PackRcJoystickWord packs Web RC inputs into the official Beni-SDK 64-bit /cmd/rc/joystick
// bitfield decoded by md_function_v2 (verified from Mondo-Robotics/Beni-SDK + live captures):
//
//	[0..10]  ch0 forward     (0..2000, center 1000; >1000 forward)
//	[11..21] ch1 yaw         (0..2000, center 1000; <1000 left/+yaw, >1000 right/-yaw)
//	[22..32] ch2 gimbal_yaw  (0..2000, center 1000)
//	[33..38] ch3 pitch       (0..62,   center 31)
//	[39..44] ch4 roll        (0..62,   center 31)
//	[45..49] ch5 height      (0..31,   stock standing mid=16)
//	[50]     jump_cmd        (hold 10 frames @ 50Hz; 0.42s cooldown)
//	[51..53] nav_level       (0)
//	[54..55] max_speed       (0=soft, 1=standard, 2=sport)
//	[56..57] nav_flag        (0=off, 1=obstacle_avoidance, 2=auto_jump)
//	[58]     ispause         (1=paused/estop)
//	[59]     islock          (0=Stand/Active, 1=Sit/Release)
//	[62]     jump_mode       (1=standing long jump when speed < 0.1 m/s)
func PackRcJoystickWord(c CtrlCmdInput) uint64 {
	ch0 := uint64(math.Round(1000.0 + clampF64(float64(c.VelX), -1.0, 1.0)*1000.0))
	ch1 := uint64(math.Round(1000.0 - clampF64(float64(c.YawRate), -1.0, 1.0)*1000.0))
	ch2 := uint64(math.Round(1000.0 + clampF64(float64(c.GimbalYaw), -1.0, 1.0)*1000.0))
	ch3 := uint64(math.Round(31.0 + clampF64(float64(c.PitchAngle)/0.35, -1.0, 1.0)*31.0))
	ch4 := uint64(math.Round(31.0 + clampF64(float64(c.RollAngle)/0.35, -1.0, 1.0)*31.0))

	hNorm := 16.0 / 31.0
	if c.Height > 0 {
		hNorm = clampF64((float64(c.Height)-0.11)/(0.55-0.11), 0.0, 1.0)
	}
	ch5 := uint64(math.Round(hNorm * 31.0))

	maxSpeed := uint64(c.LocoProfile)
	if maxSpeed > 2 {
		maxSpeed = 2
	}
	navFlag := uint64(c.NavFlag)
	if navFlag > 2 {
		navFlag = 2
	}

	var w uint64
	w |= (ch0 & 0x7ff) << 0
	w |= (ch1 & 0x7ff) << 11
	w |= (ch2 & 0x7ff) << 22
	w |= (ch3 & 0x3f) << 33
	w |= (ch4 & 0x3f) << 39
	w |= (ch5 & 0x1f) << 45
	if c.ActionTrig != 0 {
		w |= 1 << 50
	}
	w |= (maxSpeed & 0x3) << 54
	w |= (navFlag & 0x3) << 56
	if c.PauseFlag {
		w |= 1 << 58
	}
	if c.TargetState == 0 {
		w |= 1 << 59 // islock=1 -> Sit / Release
	}
	if c.JumpMode != 0 {
		w |= 1 << 62 // jump_mode=1 -> standing long jump (<0.1 m/s)
	}
	return w
}

// BuildRcJoystickPacket builds a 56-byte (0x38) /cmd/rc/joystick wire frame consumed
// by md_function_v2's native app joystick handler (zero arbitration conflict with md_control).
func BuildRcJoystickPacket(seq uint32, monoNS, realNS uint64, c CtrlCmdInput) []byte {
	buf := make([]byte, 56)
	buf[0], buf[1], buf[2], buf[3] = 0x01, 0x02, 0x01, 0x00
	binary.LittleEndian.PutUint32(buf[4:8], 0x00000309)
	binary.LittleEndian.PutUint32(buf[8:12], seq)
	binary.LittleEndian.PutUint32(buf[12:16], 0x10) // 16-byte body [0x28..0x37]
	binary.LittleEndian.PutUint64(buf[16:24], monoNS)
	binary.LittleEndian.PutUint64(buf[24:32], realNS)
	binary.LittleEndian.PutUint64(buf[32:40], realNS)
	// [0x28..0x2f] reserved/zero
	binary.LittleEndian.PutUint64(buf[48:56], PackRcJoystickWord(c))
	return buf
}

// BuildCtrlCmdPacket builds a stock-exact 144-byte /cmd/control/ctrl_cmd payload.
func BuildCtrlCmdPacket(seq uint32, monoNS, realNS uint64, c CtrlCmdInput) []byte {
	buf := make([]byte, 144)
	// Wire header (40 bytes matching live stock /cmd/control/ctrl_cmd capture)
	buf[0], buf[1], buf[2], buf[3] = 0x01, 0x02, 0x01, 0x00
	binary.LittleEndian.PutUint32(buf[4:8], 0x00000309) // source_id
	binary.LittleEndian.PutUint32(buf[8:12], seq)       // seq
	binary.LittleEndian.PutUint32(buf[12:16], 0x68)     // body_len = 104
	binary.LittleEndian.PutUint64(buf[16:24], monoNS)   // CLOCK_MONOTONIC ns
	binary.LittleEndian.PutUint64(buf[24:32], realNS)   // CLOCK_REALTIME ns
	binary.LittleEndian.PutUint64(buf[32:40], realNS)   // CLOCK_REALTIME ns

	// Data payload starts at 0x2c
	buf[0x2c] = 1 // horizontal_mode = velocity
	buf[0x2d] = 0 // horizontal_frame = 0 (stock default)
	binary.LittleEndian.PutUint32(buf[0x30:0x34], math.Float32bits(c.VelX))
	binary.LittleEndian.PutUint32(buf[0x34:0x38], math.Float32bits(c.VelY))
	buf[0x40] = 1 // yaw_mode = rate
	binary.LittleEndian.PutUint32(buf[0x44:0x48], math.Float32bits(c.YawRate))
	buf[0x4c] = 1 // gimbal_yaw_mode
	buf[0x4d] = 1 // gimbal_pitch_mode
	binary.LittleEndian.PutUint32(buf[0x50:0x54], math.Float32bits(c.GimbalYaw))
	binary.LittleEndian.PutUint32(buf[0x58:0x5c], math.Float32bits(c.GimbalPitch))
	h := c.Height
	if h <= 0 {
		h = 0.11
	}
	binary.LittleEndian.PutUint32(buf[0x5c:0x60], math.Float32bits(h))
	binary.LittleEndian.PutUint32(buf[0x60:0x64], math.Float32bits(c.PitchAngle))
	binary.LittleEndian.PutUint32(buf[0x64:0x68], math.Float32bits(c.RollAngle))
	buf[0x68] = c.LocoProfile
	buf[0x69] = c.ActionTrig
	buf[0x6a] = c.TargetState
	binary.LittleEndian.PutUint32(buf[0x6c:0x70], math.Float32bits(c.JumpHeight))
	binary.LittleEndian.PutUint32(buf[0x70:0x74], math.Float32bits(c.JumpDist))
	binary.LittleEndian.PutUint64(buf[0x78:0x80], monoNS) // timestamp_ns (CLOCK_MONOTONIC)
	return buf
}
