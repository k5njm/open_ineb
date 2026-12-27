package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ledDefaultDir = "/md/etc"
	ledPixelCount = 14
)

var validLedFilename = regexp.MustCompile(`^led_[a-zA-Z0-9][a-zA-Z0-9_-]{0,60}\.csv$`)

type LedFrame struct {
	DurationMS int       `json:"ms"`
	LEDs       [14]uint32 `json:"leds"`
}

type LedFileInfo struct {
	Name           string `json:"name"`
	SizeBytes      int64  `json:"size_bytes"`
	FrameCount     int    `json:"frame_count"`
	TotalMS        int    `json:"total_ms"`
	IsStockBackup  bool   `json:"is_stock_backup"`
	HasStockBackup bool   `json:"has_stock_backup"`
	ModTime        string `json:"mod_time"`
}

// BuildLedCtrlPacket builds the hardware-verified 112-byte /cmd/led/ctrl_oneway payload:
//   - 40-byte wire header <IIIIQQQ: (0x00010201, 0x1b1a, 0, 72, ts_ns, ts_ns, ts_ns)
//   - 72-byte body <IIQ14I: (0, seq, ts_us, 14 * uint32 0xRRGGBBWW little-endian)
func BuildLedCtrlPacket(seq uint32, tsNS uint64, leds [14]uint32) []byte {
	buf := make([]byte, 112)
	binary.LittleEndian.PutUint32(buf[0:4], 0x00010201)
	binary.LittleEndian.PutUint32(buf[4:8], 0x1b1a)
	binary.LittleEndian.PutUint32(buf[8:12], 0)
	binary.LittleEndian.PutUint32(buf[12:16], 72)
	binary.LittleEndian.PutUint64(buf[16:24], tsNS)
	binary.LittleEndian.PutUint64(buf[24:32], tsNS)
	binary.LittleEndian.PutUint64(buf[32:40], tsNS)

	binary.LittleEndian.PutUint32(buf[40:44], 0)
	binary.LittleEndian.PutUint32(buf[44:48], seq)
	binary.LittleEndian.PutUint64(buf[48:56], tsNS/1000)
	for i := 0; i < ledPixelCount; i++ {
		off := 56 + i*4
		binary.LittleEndian.PutUint32(buf[off:off+4], leds[i])
	}
	return buf
}

// BuildLedEffectCtrlPacket builds the hardware-verified 176-byte /cmd/led/effect_ctrl payload:
//   - 40-byte wire header <IIIIQQQ: (0x00010201, 0x1b1a, 0, 136, ts_ns, ts_ns, ts_ns)
//   - 136-byte body: <IBBH (0, action, play_count, 0) + 128-byte null-padded csv_path
// Actions: 0=play_csv (play_count=0 -> infinite loop), 1=stop, 2=pause, 3=resume.
func BuildLedEffectCtrlPacket(tsNS uint64, action, playCount uint8, csvPath string) []byte {
	buf := make([]byte, 176)
	binary.LittleEndian.PutUint32(buf[0:4], 0x00010201)
	binary.LittleEndian.PutUint32(buf[4:8], 0x1b1a)
	binary.LittleEndian.PutUint32(buf[8:12], 0)
	binary.LittleEndian.PutUint32(buf[12:16], 136)
	binary.LittleEndian.PutUint64(buf[16:24], tsNS)
	binary.LittleEndian.PutUint64(buf[24:32], tsNS)
	binary.LittleEndian.PutUint64(buf[32:40], tsNS)

	binary.LittleEndian.PutUint32(buf[40:44], 0)
	buf[44] = action
	buf[45] = playCount
	binary.LittleEndian.PutUint16(buf[46:48], 0)
	if len(csvPath) > 127 {
		csvPath = csvPath[:127]
	}
	copy(buf[48:176], csvPath)
	return buf
}

func isStockBackupName(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), "_stock.csv")
}

func stockBackupName(name string) string {
	stem := strings.TrimSuffix(name, ".csv")
	return stem + "_stock.csv"
}

func ParseLedCSV(r io.Reader) ([]LedFrame, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var frames []LedFrame
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 15 {
			// Skip optional text header row if present
			if lineNo == 1 {
				continue
			}
			return nil, fmt.Errorf("line %d: expected 15 columns, got %d", lineNo, len(parts))
		}
		dur, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil {
			if lineNo == 1 {
				continue
			}
			return nil, fmt.Errorf("line %d: invalid duration %q", lineNo, parts[0])
		}
		if dur < 1 {
			dur = 20
		}
		var f LedFrame
		f.DurationMS = dur
		for i := 0; i < ledPixelCount; i++ {
			tok := strings.TrimSpace(parts[i+1])
			tok = strings.TrimPrefix(strings.TrimPrefix(tok, "0x"), "0X")
			v, err := strconv.ParseUint(tok, 16, 32)
			if err != nil {
				return nil, fmt.Errorf("line %d col %d: invalid hex %q", lineNo, i+1, parts[i+1])
			}
			f.LEDs[i] = uint32(v)
		}
		frames = append(frames, f)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return frames, nil
}

func FormatLedCSV(frames []LedFrame) string {
	var sb strings.Builder
	sb.Grow(len(frames) * 132)
	for _, f := range frames {
		dur := f.DurationMS
		if dur < 1 {
			dur = 20
		}
		sb.WriteString(strconv.Itoa(dur))
		for i := 0; i < ledPixelCount; i++ {
			sb.WriteByte(',')
			fmt.Fprintf(&sb, "%08X", f.LEDs[i])
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// LedStore manages safe read/write/backup/restore of led_*.csv files in dir (default /md/etc).
type LedStore struct {
	Dir string
}

func NewLedStore(dir string) *LedStore {
	if dir == "" {
		dir = ledDefaultDir
	}
	return &LedStore{Dir: dir}
}

func (s *LedStore) safePath(name string) (string, error) {
	if !validLedFilename.MatchString(name) {
		return "", fmt.Errorf("invalid LED filename %q (must match led_<name>.csv)", name)
	}
	return filepath.Join(s.Dir, name), nil
}

func (s *LedStore) List() ([]LedFileInfo, bool, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, false, err
	}
	present := make(map[string]bool)
	for _, e := range entries {
		if !e.IsDir() {
			present[e.Name()] = true
		}
	}
	var out []LedFileInfo
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !validLedFilename.MatchString(name) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		f, err := os.Open(filepath.Join(s.Dir, name))
		var cnt, totalMS int
		if err == nil {
			if frames, err2 := ParseLedCSV(f); err2 == nil {
				cnt = len(frames)
				for _, fr := range frames {
					totalMS += fr.DurationMS
				}
			}
			_ = f.Close()
		}
		isStock := isStockBackupName(name)
		hasBackup := !isStock && present[stockBackupName(name)]
		out = append(out, LedFileInfo{
			Name:           name,
			SizeBytes:      info.Size(),
			FrameCount:     cnt,
			TotalMS:        totalMS,
			IsStockBackup:  isStock,
			HasStockBackup: hasBackup,
			ModTime:        info.ModTime().Format("2006-01-02 15:04:05"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	// Check if directory is writable
	writable := false
	if tf, err := os.CreateTemp(s.Dir, ".led_write_probe_*"); err == nil {
		writable = true
		p := tf.Name()
		_ = tf.Close()
		_ = os.Remove(p)
	}
	return out, writable, nil
}

func (s *LedStore) Load(name string) ([]LedFrame, bool, bool, error) {
	full, err := s.safePath(name)
	if err != nil {
		return nil, false, false, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, false, false, err
	}
	defer f.Close()
	frames, err := ParseLedCSV(f)
	if err != nil {
		return nil, false, false, err
	}
	isStock := isStockBackupName(name)
	_, berr := os.Stat(filepath.Join(s.Dir, stockBackupName(name)))
	hasBackup := !isStock && berr == nil
	return frames, isStock, hasBackup, nil
}

// Save writes frames to <name>, refusing *_stock.csv targets and auto-backing up
// an existing target to <stem>_stock.csv on first modification.
func (s *LedStore) Save(name string, frames []LedFrame, allowBackup bool) (backedUp string, err error) {
	if isStockBackupName(name) {
		return "", fmt.Errorf("refusing to modify protected stock backup %s", name)
	}
	if len(frames) == 0 {
		return "", fmt.Errorf("cannot save empty animation")
	}
	if len(frames) > 10000 {
		return "", fmt.Errorf("too many frames (%d > 10000)", len(frames))
	}
	full, err := s.safePath(name)
	if err != nil {
		return "", err
	}
	// If target exists and no *_stock.csv backup exists yet, preserve it first!
	if allowBackup {
		if _, stErr := os.Stat(full); stErr == nil {
			bname := stockBackupName(name)
			bpath := filepath.Join(s.Dir, bname)
			if _, bErr := os.Stat(bpath); os.IsNotExist(bErr) {
				orig, rErr := os.ReadFile(full)
				if rErr != nil {
					return "", fmt.Errorf("failed reading original for backup: %w", rErr)
				}
				if wErr := os.WriteFile(bpath, orig, 0644); wErr != nil {
					return "", fmt.Errorf("failed creating stock backup %s: %w", bname, wErr)
				}
				backedUp = bname
			}
		}
	}

	csvText := FormatLedCSV(frames)
	tmp, err := os.CreateTemp(s.Dir, ".led_save_*.tmp")
	if err != nil {
		return backedUp, fmt.Errorf("cannot write to %s (is /md mounted rw?): %w", s.Dir, err)
	}
	tmpPath := tmp.Name()
	if _, err := io.WriteString(tmp, csvText); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return backedUp, err
	}
	if err := tmp.Chmod(0644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return backedUp, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return backedUp, err
	}
	if err := os.Rename(tmpPath, full); err != nil {
		_ = os.Remove(tmpPath)
		return backedUp, err
	}
	return backedUp, nil
}

func (s *LedStore) RestoreStock(name string) error {
	if isStockBackupName(name) {
		return fmt.Errorf("specify the target filename, not the _stock.csv backup")
	}
	full, err := s.safePath(name)
	if err != nil {
		return err
	}
	bpath := filepath.Join(s.Dir, stockBackupName(name))
	data, err := os.ReadFile(bpath)
	if err != nil {
		return fmt.Errorf("no stock backup %s found", stockBackupName(name))
	}
	tmp, err := os.CreateTemp(s.Dir, ".led_restore_*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	_ = tmp.Chmod(0644)
	_ = tmp.Close()
	return os.Rename(tmpPath, full)
}

func (s *LedStore) DeleteCustom(name string) error {
	if isStockBackupName(name) {
		return fmt.Errorf("refusing to delete stock backup %s", name)
	}
	// Protect known built-in animations and anything with a _stock.csv backup
	protected := map[string]bool{
		"led_daily.csv": true, "led_startup.csv": true, "led_shutdown.csv": true,
		"led_game_mode.csv": true, "led_game_pause.csv": true,
		"led_uwb_pairing_blue.csv": true, "led_uwb_pairing_yellow.csv": true, "led_uwb_success.csv": true,
	}
	if protected[name] {
		return fmt.Errorf("refusing to delete built-in stock animation %s (use Restore Stock instead)", name)
	}
	full, err := s.safePath(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(s.Dir, stockBackupName(name))); err == nil {
		return fmt.Errorf("refusing to delete %s because a stock backup exists", name)
	}
	return os.Remove(full)
}

// LedController drives /cmd/led/ctrl_oneway live via md_busmon while holding a
// single frame or playing an animation, and releases cleanly to let md_sys resume idle eyes.
type LedController struct {
	store       *LedStore
	frameSample func() []byte

	mu          sync.Mutex
	mode        string // "idle", "hold", "playing", "native"
	activeName  string
	curLEDs     [14]uint32
	playFrames  []LedFrame
	playLoop    bool
	playIdx     int
	playNextAt  time.Time
	brightness  float64 // manual brightness 0.0..1.0
	autoDim     bool
	emaLuma     float64
	hasLuma     bool
	autoTarget  float64
	seq                     uint32
	proc                    *exec.Cmd
	procDone                chan struct{}
	stdin                   io.WriteCloser
	cmdFactory              func() *exec.Cmd
	stopCh                  chan struct{}
	lastNativeH             time.Time
	nativeHeartbeatInFlight atomic.Bool
}

func NewLedController(store *LedStore) *LedController {
	lc := &LedController{
		store:      store,
		mode:       "idle",
		brightness: 1.0,
		autoTarget: 0.55,
		stopCh:     make(chan struct{}),
	}
	go lc.loop()
	go lc.autoDimLoop()
	return lc
}

func (lc *LedController) SetFrameSampler(fn func() []byte) {
	lc.mu.Lock()
	lc.frameSample = fn
	lc.mu.Unlock()
}

func (lc *LedController) effectiveBrightnessLocked() float64 {
	if lc.autoDim && lc.hasLuma {
		return clampF64(lc.autoTarget, 0.0, 1.0)
	}
	return clampF64(lc.brightness, 0.0, 1.0)
}

func (lc *LedController) sampleRoomLightOnce() {
	lc.mu.Lock()
	fn := lc.frameSample
	lc.mu.Unlock()
	if fn == nil {
		return
	}
	jpg := fn()
	luma, ok := MeasureRoomLuma(jpg)
	if !ok {
		return
	}
	lc.mu.Lock()
	if !lc.hasLuma {
		lc.emaLuma = luma
		lc.hasLuma = true
	} else {
		lc.emaLuma = 0.75*lc.emaLuma + 0.25*luma
	}
	lc.autoTarget = LumaToEyeBrightness(lc.emaLuma)
	lc.mu.Unlock()
}

func (lc *LedController) autoDimLoop() {
	tick := time.NewTicker(2500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-lc.stopCh:
			return
		case <-tick.C:
			lc.mu.Lock()
			enabled := lc.autoDim
			lc.mu.Unlock()
			if !enabled {
				continue
			}
			lc.sampleRoomLightOnce()
		}
	}
}

func (lc *LedController) Stop() {
	close(lc.stopCh)
	lc.mu.Lock()
	lc.mode = "idle"
	lc.stopProcLocked()
	lc.mu.Unlock()
}

func (lc *LedController) ensureProcLocked() error {
	if lc.proc != nil && lc.stdin != nil {
		return nil
	}
	var cmd *exec.Cmd
	if lc.cmdFactory != nil {
		cmd = lc.cmdFactory()
	} else {
		cmd = exec.Command("/md/bin/md_busmon", "topic", "publish", "-t", "/cmd/led/ctrl_oneway", "--stdin-hex", "--on-full", "drop")
		cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH=/md/lib:/usr/hobot/lib")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return err
	}
	done := make(chan struct{})
	lc.proc = cmd
	lc.procDone = done
	lc.stdin = stdin
	go func(c *exec.Cmd, d chan struct{}) {
		_ = c.Wait()
		close(d)
		lc.mu.Lock()
		if lc.proc == c {
			lc.proc = nil
			lc.procDone = nil
			lc.stdin = nil
		}
		lc.mu.Unlock()
	}(cmd, done)
	return nil
}

func (lc *LedController) stopProcLocked() {
	if lc.stdin != nil {
		_ = lc.stdin.Close()
		lc.stdin = nil
	}
	proc := lc.proc
	done := lc.procDone
	lc.proc = nil
	lc.procDone = nil
	if proc == nil {
		return
	}
	if done != nil {
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-done:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	if proc.Process != nil {
		_ = proc.Process.Kill()
	}
	if done != nil {
		<-done
	}
}

func scaleRGBW(v uint32, b float64) uint32 {
	if b >= 0.999 {
		return v
	}
	if b <= 0 {
		return 0
	}
	sc := func(ch uint32) uint32 {
		x := uint32(float64(ch)*b + 0.5)
		if x > 255 {
			x = 255
		}
		return x
	}
	r := sc((v >> 24) & 0xff)
	g := sc((v >> 16) & 0xff)
	bl := sc((v >> 8) & 0xff)
	w := sc(v & 0xff)
	return (r << 24) | (g << 16) | (bl << 8) | w
}

func (lc *LedController) sendFrameLocked(leds [14]uint32) {
	if err := lc.ensureProcLocked(); err != nil {
		log.Printf("[leds] md_busmon publish unavailable: %v", err)
		return
	}
	eff := lc.effectiveBrightnessLocked()
	var scaled [14]uint32
	for i := 0; i < ledPixelCount; i++ {
		scaled[i] = scaleRGBW(leds[i], eff)
	}
	lc.seq++
	pkt := BuildLedCtrlPacket(lc.seq, uint64(time.Now().UnixNano()), scaled)
	line := hex.EncodeToString(pkt) + "\n"
	if _, err := io.WriteString(lc.stdin, line); err != nil {
		lc.stopProcLocked()
	}
}

func (lc *LedController) loop() {
	tick := time.NewTicker(20 * time.Millisecond) // 50 Hz max playback resolution
	defer tick.Stop()
	lastPush := time.Time{}

	for {
		select {
		case <-lc.stopCh:
			return
		case now := <-tick.C:
			lc.mu.Lock()
			switch lc.mode {
			case "hold":
				// Push at ~20 Hz (50ms) so md_sys idle animation does not overwrite
				if now.Sub(lastPush) >= 50*time.Millisecond {
					lc.sendFrameLocked(lc.curLEDs)
					lastPush = now
				}
			case "playing":
				if len(lc.playFrames) == 0 {
					lc.mode = "idle"
					lc.activeName = ""
					lc.stopProcLocked()
					break
				}
				advanced := false
				if now.After(lc.playNextAt) || lc.playNextAt.IsZero() {
					if lc.playIdx >= len(lc.playFrames) {
						if lc.playLoop {
							lc.playIdx = 0
						} else {
							lc.mode = "idle"
							lc.activeName = ""
							lc.playFrames = nil
							lc.stopProcLocked()
							break
						}
					}
					fr := lc.playFrames[lc.playIdx]
					lc.curLEDs = fr.LEDs
					dur := fr.DurationMS
					if dur < 20 {
						dur = 20
					}
					lc.playNextAt = now.Add(time.Duration(dur) * time.Millisecond)
					lc.playIdx++
					advanced = true
				}
				if advanced || now.Sub(lastPush) >= 50*time.Millisecond {
					lc.sendFrameLocked(lc.curLEDs)
					lastPush = now
				}
			case "native":
				// Send action=4 heartbeat periodically so md_sys keeps playing custom infinite CSVs
				if now.Sub(lc.lastNativeH) >= 2*time.Second && lc.nativeHeartbeatInFlight.CompareAndSwap(false, true) {
					lc.lastNativeH = now
					go func() {
						defer lc.nativeHeartbeatInFlight.Store(false)
						_ = lc.PublishNativeEffect(4, 0, "")
					}()
				}
			}
			lc.mu.Unlock()
		}
	}
}

// ---- HTTP Handlers ---------------------------------------------------------

func (lc *LedController) statusMapLocked() map[string]any {
	var roomLuma any
	if lc.hasLuma {
		roomLuma = roundN(lc.emaLuma, 1)
	}
	return map[string]any{
		"mode":                   lc.mode,
		"active_name":            lc.activeName,
		"leds":                   lc.curLEDs,
		"play_idx":               lc.playIdx,
		"play_total":             len(lc.playFrames),
		"loop":                   lc.playLoop,
		"brightness":             roundN(lc.brightness, 3),
		"manual_brightness":      roundN(lc.brightness, 3),
		"auto_dim":               lc.autoDim,
		"effective_brightness":   roundN(lc.effectiveBrightnessLocked(), 3),
		"auto_target_brightness": roundN(lc.autoTarget, 3),
		"room_luma":              roomLuma,
		"room_light":             LumaLabel(lc.emaLuma, lc.hasLuma),
	}
}

func (lc *LedController) HandleStatus(w http.ResponseWriter, r *http.Request) {
	lc.mu.Lock()
	st := lc.statusMapLocked()
	lc.mu.Unlock()
	writeJSON(w, st)
}

// HandleBrightness updates manual brightness (0..1) and/or toggles automatic room-light
// eye dimming. When idle, enabling auto-dim or dimming below 100% automatically scales
// led_daily.csv via /cmd/led/ctrl_oneway so dimming takes effect immediately on idle eyes.
func (lc *LedController) HandleBrightness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Brightness *float64 `json:"brightness,omitempty"`
		AutoDim    *bool    `json:"auto_dim,omitempty"`
		ApplyIdle  *bool    `json:"apply_idle,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	needSample := false
	lc.mu.Lock()
	if body.Brightness != nil {
		lc.brightness = clampF64(*body.Brightness, 0.0, 1.0)
		if body.AutoDim == nil {
			lc.autoDim = false
		}
	}
	if body.AutoDim != nil {
		lc.autoDim = *body.AutoDim
		if lc.autoDim {
			needSample = true
		}
	}
	lc.mu.Unlock()

	if needSample {
		lc.sampleRoomLightOnce()
	}

	applyIdle := true
	if body.ApplyIdle != nil {
		applyIdle = *body.ApplyIdle
	}
	lc.mu.Lock()
	if applyIdle {
		eff := lc.effectiveBrightnessLocked()
		if (lc.mode == "idle" || lc.mode == "native") && (lc.autoDim || eff < 0.995) {
			if frames, _, _, err := lc.store.Load("led_daily.csv"); err == nil && len(frames) > 0 {
				lc.playFrames = frames
				lc.playLoop = true
				lc.playIdx = 0
				lc.playNextAt = time.Time{}
				lc.activeName = "led_daily.csv (dimmed)"
				lc.mode = "playing"
			}
		} else if !lc.autoDim && eff >= 0.995 && lc.activeName == "led_daily.csv (dimmed)" {
			lc.mode = "idle"
			lc.activeName = ""
			lc.playFrames = nil
			lc.stopProcLocked()
		}
	}
	st := lc.statusMapLocked()
	lc.mu.Unlock()
	writeJSON(w, st)
}

func (lc *LedController) HandleFiles(w http.ResponseWriter, r *http.Request) {
	files, writable, err := lc.store.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"dir":      lc.store.Dir,
		"writable": writable,
		"files":    files,
	})
}

func (lc *LedController) HandleFile(w http.ResponseWriter, r *http.Request, name string) {
	switch r.Method {
	case http.MethodGet:
		frames, isStock, hasBackup, err := lc.store.Load(name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		totalMS := 0
		for _, f := range frames {
			totalMS += f.DurationMS
		}
		writeJSON(w, map[string]any{
			"name":             name,
			"frames":           frames,
			"frame_count":      len(frames),
			"total_ms":         totalMS,
			"is_stock_backup":  isStock,
			"has_stock_backup": hasBackup,
		})
	case http.MethodPost, http.MethodPut:
		var body struct {
			Frames      []LedFrame `json:"frames"`
			ApplyNative bool       `json:"apply_native"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		backedUp, err := lc.store.Save(name, body.Frames, true)
		if err != nil {
			code := http.StatusInternalServerError
			if strings.Contains(err.Error(), "refusing") || strings.Contains(err.Error(), "invalid") {
				code = http.StatusForbidden
			}
			http.Error(w, err.Error(), code)
			return
		}
		reloaded := false
		if name == "led_daily.csv" {
			lc.mu.Lock()
			lc.mode = "idle"
			lc.stopProcLocked()
			lc.mu.Unlock()
			if lc.HotReloadDaily() == nil {
				reloaded = true
			}
		} else if body.ApplyNative {
			if p, err := lc.store.safePath(name); err == nil {
				lc.mu.Lock()
				lc.mode = "native"
				lc.activeName = name
				lc.lastNativeH = time.Now()
				lc.stopProcLocked()
				lc.mu.Unlock()
				if lc.PublishNativeEffect(0, 0, p) == nil {
					reloaded = true
				}
			}
		}
		writeJSON(w, map[string]any{
			"ok":           true,
			"name":         name,
			"frame_count":  len(body.Frames),
			"backed_up":    backedUp,
			"hot_reloaded": reloaded,
		})
	case http.MethodDelete:
		if err := lc.store.DeleteCustom(name); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		writeJSON(w, map[string]any{"deleted": name})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (lc *LedController) PublishNativeEffect(action, playCount uint8, csvPath string) error {
	pkt := BuildLedEffectCtrlPacket(uint64(time.Now().UnixNano()), action, playCount, csvPath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/md/bin/md_busmon", "topic", "publish", "-t", "/cmd/led/effect_ctrl", "-d", hex.EncodeToString(pkt), "-c", "1")
	cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH=/md/lib:/usr/hobot/lib")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// HotReloadDaily kicks md_sys into re-reading /md/etc/led_daily.csv from disk with zero
// daemon restart by playing a 1-frame (20ms) finite CSV (play_count=1) under /md/etc/.
// Calling action=0 on led_daily.csv directly is a no-op when DAILY is already active.
func (lc *LedController) HotReloadDaily() error {
	kickPath := filepath.Join(lc.store.Dir, ".led_reload_kick.csv")
	frame := LedFrame{DurationMS: 20}
	if loaded, _, _, err := lc.store.Load("led_daily.csv"); err == nil && len(loaded) > 0 {
		frame.LEDs = loaded[0].LEDs
	}
	if err := os.WriteFile(kickPath, []byte(FormatLedCSV([]LedFrame{frame})), 0644); err != nil {
		return err
	}
	return lc.PublishNativeEffect(0, 1, kickPath)
}

func (lc *LedController) HandleEffect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Action    uint8  `json:"action"`     // 0=play_csv, 1=stop, 2=pause, 3=resume, 4=heartbeat
		PlayCount uint8  `json:"play_count"` // 0=infinite loop
		Name      string `json:"name"`       // e.g. "led_daily.csv"
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.Action > 4 {
		http.Error(w, "action must be 0..4", http.StatusBadRequest)
		return
	}
	var fullPath string
	if body.Action == 0 {
		p, err := lc.store.safePath(body.Name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if _, err := os.Stat(p); err != nil {
			http.Error(w, "CSV file not found", http.StatusNotFound)
			return
		}
		fullPath = p
	}

	// Release any ctrl_oneway live override so md_sys immediately takes control
	lc.mu.Lock()
	lc.mode = "idle"
	lc.activeName = ""
	lc.playFrames = nil
	lc.stopProcLocked()
	lc.mu.Unlock()

	if body.Action == 0 && body.Name == "led_daily.csv" {
		if err := lc.HotReloadDaily(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "action": 0, "hot_reloaded": true, "path": fullPath})
		return
	}

	if err := lc.PublishNativeEffect(body.Action, body.PlayCount, fullPath); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if body.Action == 0 && body.PlayCount == 0 {
		lc.mu.Lock()
		lc.mode = "native"
		lc.activeName = body.Name
		lc.lastNativeH = time.Now()
		lc.mu.Unlock()
	}
	writeJSON(w, map[string]any{"ok": true, "action": body.Action, "play_count": body.PlayCount, "path": fullPath})
}

func (lc *LedController) HandleRestore(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	if err := lc.store.RestoreStock(name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// If restoring led_daily.csv, release any active ctrl_oneway override and hot-reload md_sys
	reloaded := false
	if name == "led_daily.csv" {
		lc.mu.Lock()
		lc.autoDim = false
		lc.mode = "idle"
		lc.activeName = ""
		lc.playFrames = nil
		lc.stopProcLocked()
		lc.mu.Unlock()
		if lc.HotReloadDaily() == nil {
			reloaded = true
		}
	}
	writeJSON(w, map[string]any{"ok": true, "restored": name, "hot_reloaded": reloaded})
}

func (lc *LedController) HandleLiveHold(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		LEDs       [14]uint32 `json:"leds"`
		Brightness *float64   `json:"brightness,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	lc.mu.Lock()
	if body.Brightness != nil {
		b := *body.Brightness
		if b < 0 {
			b = 0
		} else if b > 1 {
			b = 1
		}
		lc.brightness = b
	}
	lc.curLEDs = body.LEDs
	lc.mode = "hold"
	lc.activeName = "live-paint"
	lc.sendFrameLocked(lc.curLEDs)
	lc.mu.Unlock()
	writeJSON(w, map[string]any{"ok": true, "mode": "hold"})
}

func (lc *LedController) HandleLivePlay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Name       string     `json:"name,omitempty"`
		Frames     []LedFrame `json:"frames,omitempty"`
		Loop       bool       `json:"loop"`
		Brightness *float64   `json:"brightness,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	frames := body.Frames
	name := body.Name
	if len(frames) == 0 && name != "" {
		loaded, _, _, err := lc.store.Load(name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		frames = loaded
	}
	if len(frames) == 0 {
		http.Error(w, "no frames provided", http.StatusBadRequest)
		return
	}
	if name == "" {
		name = "unsaved-buffer"
	}

	lc.mu.Lock()
	if body.Brightness != nil {
		b := *body.Brightness
		if b < 0 {
			b = 0
		} else if b > 1 {
			b = 1
		}
		lc.brightness = b
	}
	lc.playFrames = frames
	lc.playLoop = body.Loop
	lc.playIdx = 0
	lc.playNextAt = time.Time{}
	lc.activeName = name
	lc.mode = "playing"
	lc.mu.Unlock()
	writeJSON(w, map[string]any{"ok": true, "mode": "playing", "name": name, "frame_count": len(frames)})
}

func (lc *LedController) HandleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	lc.mu.Lock()
	wasNative := lc.mode == "native"
	lc.autoDim = false
	lc.mode = "idle"
	lc.activeName = ""
	lc.playFrames = nil
	lc.stopProcLocked()
	lc.mu.Unlock()
	if wasNative {
		_ = lc.PublishNativeEffect(1, 0, "")
	}
	writeJSON(w, map[string]any{"ok": true, "mode": "idle"})
}
