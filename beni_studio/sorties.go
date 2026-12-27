package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var blackboxLogRoot = "/blackbox/log"

type SortieInfo struct {
	ID            string         `json:"id"`
	Active        bool           `json:"active"`
	SizeBytes     int64          `json:"size_bytes"`
	TopicLogs     []string       `json:"topic_logs"`
	HMSFaults     int            `json:"hms_faults"`
	GestureFrames int            `json:"gesture_frames"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

func safeSortieDir(id string) (string, error) {
	if !strings.HasPrefix(id, "sortie_") || strings.ContainsAny(id, "/\\..") {
		return "", fmt.Errorf("invalid sortie id")
	}
	p := filepath.Join(blackboxLogRoot, id)
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("sortie not found")
	}
	return p, nil
}

func activeSortieID() string {
	target, err := os.Readlink(filepath.Join(blackboxLogRoot, "sortie_latest"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func countLinesContaining(path, needle string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	n := 0
	for sc.Scan() {
		if needle == "" || strings.Contains(sc.Text(), needle) {
			n++
		}
	}
	return n
}

func handleListSorties(w http.ResponseWriter, r *http.Request) {
	entries, err := os.ReadDir(blackboxLogRoot)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	active := activeSortieID()
	var list []SortieInfo
	for _, ent := range entries {
		name := ent.Name()
		if !ent.IsDir() || !strings.HasPrefix(name, "sortie_") {
			continue
		}
		dir := filepath.Join(blackboxLogRoot, name)
		si := SortieInfo{
			ID:        name,
			Active:    name == active,
			SizeBytes: dirSize(dir),
		}
		if b, err := os.ReadFile(filepath.Join(dir, "manual_metadata.json")); err == nil {
			var meta map[string]any
			if json.Unmarshal(b, &meta) == nil {
				si.Metadata = meta
			}
		}
		if tlogs, err := filepath.Glob(filepath.Join(dir, "topic", "topic_*.log")); err == nil {
			sort.Strings(tlogs)
			for _, tl := range tlogs {
				si.TopicLogs = append(si.TopicLogs, filepath.Base(tl))
			}
		}
		si.HMSFaults = countLinesContaining(filepath.Join(dir, "hms", "events.log"), "[FAULT]")
		if gfiles, err := filepath.Glob(filepath.Join(dir, "gesture", "*.jsonl")); err == nil {
			for _, gf := range gfiles {
				si.GestureFrames += countLinesContaining(gf, "")
			}
		}
		list = append(list, si)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID > list[j].ID })
	fwSize := dirSize("/blackbox/firmware")
	writeJSON(w, map[string]any{
		"active":            active,
		"firmware_cache_mb": roundN(float64(fwSize)/(1024*1024), 1),
		"sorties":           list,
	})
}

func handleSortieDownloadTarGz(w http.ResponseWriter, r *http.Request, id string) {
	dir, err := safeSortieDir(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", id+".tar.gz"))
	gw := gzip.NewWriter(w)
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()

	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		// Skip the 14 MB x86_64 md_blackbox_viewer copy unless ?include_viewer=1
		if filepath.Base(path) == "md_blackbox_viewer" && r.URL.Query().Get("include_viewer") != "1" {
			return nil
		}
		rel, err := filepath.Rel(blackboxLogRoot, path)
		if err != nil {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return nil
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
}

func handleSortieFiles(w http.ResponseWriter, r *http.Request, id string) {
	dir, err := safeSortieDir(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	type fileEntry struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	var files []fileEntry
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			if rel, err := filepath.Rel(dir, path); err == nil {
				files = append(files, fileEntry{Path: rel, Size: info.Size()})
			}
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	writeJSON(w, map[string]any{"id": id, "files": files})
}

func handleSortieFileGet(w http.ResponseWriter, r *http.Request, id, rel string) {
	dir, err := safeSortieDir(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	clean := filepath.Clean("/" + rel)
	full := filepath.Join(dir, clean)
	if !strings.HasPrefix(full, dir+string(os.PathSeparator)) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(full)))
	}
	http.ServeFile(w, r, full)
}

func handleSortieDelete(w http.ResponseWriter, r *http.Request, id string) {
	if id == activeSortieID() {
		http.Error(w, "cannot delete active sortie", http.StatusConflict)
		return
	}
	dir, err := safeSortieDir(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"deleted": id})
}

func handleCleanFirmwareCache(w http.ResponseWriter, r *http.Request) {
	const fwDir = "/blackbox/firmware"
	entries, err := os.ReadDir(fwDir)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var freed int64
	for _, ent := range entries {
		p := filepath.Join(fwDir, ent.Name())
		freed += dirSize(p)
		_ = os.RemoveAll(p)
	}
	writeJSON(w, map[string]any{"freed_mb": roundN(float64(freed)/(1024*1024), 1)})
}

// ---- Varint-delimited Protobuf topic_*.log reader & replay engine ----------

type topicRecord struct {
	Offset  int64
	Topic   string
	Payload []byte
}

func readVarint(br *bufio.Reader) (uint64, int, error) {
	var val uint64
	var shift uint
	var n int
	for {
		b, err := br.ReadByte()
		if err != nil {
			return 0, n, err
		}
		n++
		val |= uint64(b&0x7f) << shift
		if (b & 0x80) == 0 {
			return val, n, nil
		}
		shift += 7
		if shift > 63 {
			return 0, n, fmt.Errorf("varint overflow")
		}
	}
}

func decodeTopicEnvelope(buf []byte) (topic string, payload []byte) {
	p := 0
	for p < len(buf) {
		tag, n := binary.Uvarint(buf[p:])
		if n <= 0 {
			break
		}
		p += n
		fn := tag >> 3
		wt := tag & 7
		switch wt {
		case 2:
			ln, n2 := binary.Uvarint(buf[p:])
			if n2 <= 0 {
				return
			}
			p += n2
			if ln > uint64(len(buf)-p) {
				return
			}
			nln := int(ln)
			if fn == 1 {
				topic = string(buf[p : p+nln])
			} else if fn == 2 {
				payload = buf[p : p+nln]
			}
			p += nln
		case 0:
			_, n2 := binary.Uvarint(buf[p:])
			if n2 <= 0 {
				return
			}
			p += n2
		case 1:
			if len(buf)-p < 8 {
				return
			}
			p += 8
		case 5:
			if len(buf)-p < 4 {
				return
			}
			p += 4
		default:
			return
		}
	}
	return
}

type ReplaySample struct {
	File     string  `json:"file"`
	Offset   int64   `json:"offset"`
	RelSec   float64 `json:"t"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	YawDeg   float64 `json:"yaw"`
	PitchDeg float64 `json:"pitch"`
	RollDeg  float64 `json:"roll"`
	HeightM  float64 `json:"h"`
	Speed    float64 `json:"spd"`
	State    string  `json:"st"`
	Targets  int     `json:"tgt"`
}

// handleSortieReplaySummary scans topic_*.log files quickly and produces a ~300-point
// seekable timeline + 2D trajectory + topic byte stats + HMS events.
func handleSortieReplaySummary(w http.ResponseWriter, r *http.Request, id string) {
	dir, err := safeSortieDir(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	tlogs, _ := filepath.Glob(filepath.Join(dir, "topic", "topic_*.log"))
	sort.Strings(tlogs)
	if len(tlogs) == 0 {
		http.Error(w, "no topic logs in sortie", http.StatusNotFound)
		return
	}

	// Optional filter to a single file for ultra-fast scanning
	onlyFile := r.URL.Query().Get("file")
	var selected []string
	var totalBytes int64
	for _, tl := range tlogs {
		if onlyFile != "" && filepath.Base(tl) != onlyFile {
			continue
		}
		if st, err := os.Stat(tl); err == nil {
			totalBytes += st.Size()
		}
		selected = append(selected, tl)
	}
	if len(selected) == 0 {
		selected = tlogs[:1]
	}

	// Stride so we produce ~350 evenly spaced samples across the selected files
	strideBytes := totalBytes / 350
	if strideBytes < 65536 {
		strideBytes = 65536
	}

	topicBytes := make(map[string]int64)
	topicCounts := make(map[string]int)
	var samples []ReplaySample
	var firstTS uint64

	var lastCtrl *ControlStatus
	var lastPose *RobotPose
	var lastTargets int
	var bytesSinceSample int64 = strideBytes

	recBuf := make([]byte, 0, 32768)

	for _, tl := range selected {
		fname := filepath.Base(tl)
		f, err := os.Open(tl)
		if err != nil {
			continue
		}
		br := bufio.NewReaderSize(f, 256*1024)
		var pos int64
		for {
			recOff := pos
			recLen, vn, err := readVarint(br)
			if err != nil || recLen == 0 || recLen > 4*1024*1024 {
				break
			}
			if cap(recBuf) < int(recLen) {
				recBuf = make([]byte, recLen)
			} else {
				recBuf = recBuf[:recLen]
			}
			if _, err := io.ReadFull(br, recBuf); err != nil {
				break
			}
			step := int64(vn) + int64(recLen)
			pos += step
			bytesSinceSample += step

			topic, payload := decodeTopicEnvelope(recBuf)
			if topic == "" {
				continue
			}
			topicBytes[topic] += step
			topicCounts[topic]++

			switch topic {
			case "/status/control/status":
				if c, ok := ParseControlStatus(payload); ok {
					lastCtrl = c
					if firstTS == 0 && c.TimestampNS > 0 {
						firstTS = c.TimestampNS
					}
				}
			case "/data/robot/pose_worldframe":
				if p, ok := ParseRobotPose(payload); ok {
					lastPose = p
					if firstTS == 0 && p.TimestampNS > 0 {
						firstTS = p.TimestampNS
					}
				}
			case "/data/tracking/target_data":
				if t, ok := ParseTrackingTargets(payload); ok {
					lastTargets = t.Count
				}
			}

			if bytesSinceSample >= strideBytes && (lastCtrl != nil || lastPose != nil) {
				bytesSinceSample = 0
				s := ReplaySample{
					File:    fname,
					Offset:  recOff,
					Targets: lastTargets,
				}
				var ts uint64
				if lastCtrl != nil {
					ts = lastCtrl.TimestampNS
					s.PitchDeg = lastCtrl.PitchDeg
					s.RollDeg = lastCtrl.RollDeg
					s.YawDeg = lastCtrl.YawDeg
					s.HeightM = lastCtrl.HeightM
					s.Speed = roundN(lastCtrl.VelX, 2)
					s.State = lastCtrl.State
				}
				if lastPose != nil {
					if ts == 0 {
						ts = lastPose.TimestampNS
					}
					s.X = lastPose.PosXYZ[0]
					s.Y = lastPose.PosXYZ[1]
				}
				if firstTS > 0 && ts >= firstTS {
					s.RelSec = roundN(float64(ts-firstTS)/1e9, 1)
				}
				samples = append(samples, s)
			}
		}
		_ = f.Close()
	}

	// Read HMS event lines
	var hmsLines []string
	if f, err := os.Open(filepath.Join(dir, "hms", "events.log")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() && len(hmsLines) < 200 {
			hmsLines = append(hmsLines, sc.Text())
		}
		_ = f.Close()
	}

	// Top topic breakdown
	type tstat struct {
		Topic string  `json:"topic"`
		MB    float64 `json:"mb"`
		Recs  int     `json:"recs"`
	}
	var breakdown []tstat
	for t, b := range topicBytes {
		breakdown = append(breakdown, tstat{Topic: t, MB: roundN(float64(b)/(1024*1024), 2), Recs: topicCounts[t]})
	}
	sort.Slice(breakdown, func(i, j int) bool { return breakdown[i].MB > breakdown[j].MB })
	if len(breakdown) > 20 {
		breakdown = breakdown[:20]
	}

	var allFiles []string
	for _, tl := range tlogs {
		allFiles = append(allFiles, filepath.Base(tl))
	}

	writeJSON(w, map[string]any{
		"id":         id,
		"files":      allFiles,
		"scanned":    len(selected),
		"samples":    samples,
		"hms_events": hmsLines,
		"topics":     breakdown,
	})
}

// handleSortieReplayFrame seeks directly to file+offset and reads a ~512 KB window to assemble
// the nearest synchronized attitude, VIO pose, targets, depth map, and rectified left-eye JPEG.
func handleSortieReplayFrame(w http.ResponseWriter, r *http.Request, id string) {
	dir, err := safeSortieDir(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	fname := filepath.Base(r.URL.Query().Get("file"))
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || off < 0 || !strings.HasPrefix(fname, "topic_") {
		http.Error(w, "invalid file or offset", http.StatusBadRequest)
		return
	}
	full := filepath.Join(dir, "topic", fname)
	f, err := os.Open(full)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	br := bufio.NewReaderSize(f, 128*1024)
	recBuf := make([]byte, 0, 32768)

	var ctrl *ControlStatus
	var pose *RobotPose
	var targets *TrackingTargets
	var depthJPEG string
	var depthStats *DepthFrame
	var leftThumbJPEG string

	var readBytes int64
	for readBytes < 768*1024 {
		recLen, vn, err := readVarint(br)
		if err != nil || recLen == 0 || recLen > 4*1024*1024 {
			break
		}
		if cap(recBuf) < int(recLen) {
			recBuf = make([]byte, recLen)
		} else {
			recBuf = recBuf[:recLen]
		}
		if _, err := io.ReadFull(br, recBuf); err != nil {
			break
		}
		readBytes += int64(vn) + int64(recLen)

		topic, payload := decodeTopicEnvelope(recBuf)
		switch topic {
		case "/status/control/status":
			if ctrl == nil {
				ctrl, _ = ParseControlStatus(payload)
			}
		case "/data/robot/pose_worldframe":
			if pose == nil {
				pose, _ = ParseRobotPose(payload)
			}
		case "/data/tracking/target_data":
			if targets == nil {
				targets, _ = ParseTrackingTargets(payload)
			}
		case "/data/log/vae_depth_data", "/data/log/vae_data":
			if depthJPEG == "" {
				if df, ok := ParseDepthFrame(payload); ok {
					depthJPEG = base64.StdEncoding.EncodeToString(RenderDepthJPEG(df))
					cp := *df
					cp.Raw = nil
					depthStats = &cp
				}
			}
		case "/data/pnl/debug_rect_small_l":
			if leftThumbJPEG == "" {
				if jpg := ExtractEmbeddedJPEG(payload); len(jpg) > 0 {
					leftThumbJPEG = base64.StdEncoding.EncodeToString(jpg)
				}
			}
		}
		if ctrl != nil && pose != nil && depthJPEG != "" && leftThumbJPEG != "" {
			break
		}
	}

	writeJSON(w, map[string]any{
		"file":            fname,
		"offset":          off,
		"control":         ctrl,
		"robot_pose":      pose,
		"targets":         targets,
		"depth":           depthStats,
		"depth_jpeg_b64":  depthJPEG,
		"left_jpeg_b64":   leftThumbJPEG,
	})
}
