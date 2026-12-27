package main

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"
)

const (
	sdkJumpHoldFrames = 10                     // Official Beni-SDK: hold jump_cmd 10 frames @ 50Hz (clear on frame 11)
	sdkJumpCooldown   = 420 * time.Millisecond // Official Beni-SDK: 0.42s jump cooldown
)

// RemoteController publishes 56-byte /cmd/rc/joystick packets at 50 Hz via Beni's native
// md_busmon publisher while engaged, with a strict 350 ms server-side deadman watchdog
// and official Beni-SDK 10-frame jump hold / 0.42s jump cooldown semantics.
type RemoteController struct {
	mu                sync.Mutex
	engaged           bool
	lastBeat          time.Time
	curCmd            CtrlCmdInput
	jumpHoldLeft      int
	jumpHoldMode      uint8
	jumpCooldownUntil time.Time
	seq               uint32
	proc              *exec.Cmd
	procDone          chan struct{}
	stdin             io.WriteCloser
	cmdFactory        func() *exec.Cmd
	stopGrace         time.Duration
	stopCh            chan struct{}
}

func NewRemoteController() *RemoteController {
	rc := &RemoteController{
		// Default TargetState=3 (islock=0 Stand/Active), Height=0.337 (stock mid ch5=16),
		// LocoProfile=1 (Normal gear).
		curCmd:    CtrlCmdInput{Height: 0.337, LocoProfile: 1, TargetState: 3},
		stopGrace: 250 * time.Millisecond,
		stopCh:    make(chan struct{}),
	}
	go rc.loop()
	return rc
}

func (rc *RemoteController) Stop() {
	close(rc.stopCh)
	rc.mu.Lock()
	rc.engaged = false
	rc.jumpHoldLeft = 0
	rc.jumpHoldMode = 0
	rc.stopProcLocked(rc.stopGrace)
	rc.mu.Unlock()
}

func (rc *RemoteController) ensureProcLocked() error {
	if rc.proc != nil && rc.stdin != nil {
		return nil
	}
	var cmd *exec.Cmd
	if rc.cmdFactory != nil {
		cmd = rc.cmdFactory()
	} else {
		cmd = exec.Command("/md/bin/md_busmon", "topic", "publish", "-t", "/cmd/rc/joystick", "--stdin-hex", "--on-full", "drop")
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
	rc.proc = cmd
	rc.procDone = done
	rc.stdin = stdin
	go func(c *exec.Cmd, d chan struct{}) {
		_ = c.Wait()
		close(d)
		rc.mu.Lock()
		if rc.proc == c {
			rc.proc = nil
			rc.procDone = nil
			rc.stdin = nil
		}
		rc.mu.Unlock()
	}(cmd, done)
	return nil
}

func (rc *RemoteController) stopProcLocked(grace time.Duration) {
	if rc.stdin != nil {
		_ = rc.stdin.Close()
		rc.stdin = nil
	}
	proc := rc.proc
	done := rc.procDone
	rc.proc = nil
	rc.procDone = nil
	if proc == nil {
		return
	}
	if grace > 0 && done != nil {
		timer := time.NewTimer(grace)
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

func (rc *RemoteController) sendOnceLocked(c CtrlCmdInput) {
	if err := rc.ensureProcLocked(); err != nil {
		log.Printf("[rc] md_busmon publish unavailable: %v", err)
		return
	}
	rc.seq++
	pkt := BuildRcJoystickPacket(rc.seq, ClockMonotonicNS(), uint64(time.Now().UnixNano()), c)
	line := hex.EncodeToString(pkt) + "\n"
	if _, err := io.WriteString(rc.stdin, line); err != nil {
		rc.stopProcLocked(0)
	}
}

// stepJumpLocked computes the effective jump_cmd (bit 50) & jump_mode (bit 62) for one 50 Hz frame,
// enforcing the official Beni-SDK 10-frame hold and 0.42s cooldown (and <0.1 m/s for standing long jump).
func (rc *RemoteController) stepJumpLocked(now time.Time, cmd *CtrlCmdInput) {
	if rc.jumpHoldLeft > 0 {
		cmd.ActionTrig = 1
		cmd.JumpMode = rc.jumpHoldMode
		if rc.jumpHoldMode != 0 {
			// Standing long jump requires actual & desired speed < 0.1 m/s
			cmd.VelX = 0
			cmd.VelY = 0
			cmd.YawRate = 0
		}
		rc.jumpHoldLeft--
	} else {
		cmd.ActionTrig = 0
		cmd.JumpMode = 0
	}
}

func (rc *RemoteController) triggerJumpLocked(now time.Time, mode uint8) bool {
	if rc.jumpHoldLeft > 0 || now.Before(rc.jumpCooldownUntil) {
		return false
	}
	rc.jumpHoldLeft = sdkJumpHoldFrames
	if mode != 0 {
		rc.jumpHoldMode = 1
	} else {
		rc.jumpHoldMode = 0
	}
	rc.jumpCooldownUntil = now.Add(sdkJumpCooldown)
	return true
}

func (rc *RemoteController) loop() {
	tick := time.NewTicker(20 * time.Millisecond) // 50 Hz official Beni-SDK control cadence
	defer tick.Stop()
	for {
		select {
		case <-rc.stopCh:
			return
		case now := <-tick.C:
			rc.mu.Lock()
			if !rc.engaged {
				rc.mu.Unlock()
				continue
			}
			cmd := rc.curCmd
			// Deadman watchdog: if no browser heartbeat for 350ms, zero all motion immediately
			if now.Sub(rc.lastBeat) > 350*time.Millisecond {
				cmd.VelX = 0
				cmd.VelY = 0
				cmd.YawRate = 0
				rc.jumpHoldLeft = 0
			}
			rc.stepJumpLocked(now, &cmd)
			rc.sendOnceLocked(cmd)
			rc.mu.Unlock()
		}
	}
}

func (rc *RemoteController) HandleEngage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Engaged bool `json:"engaged"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rc.mu.Lock()
	rc.engaged = body.Engaged
	rc.lastBeat = time.Now()
	rc.jumpHoldLeft = 0
	rc.jumpHoldMode = 0
	rc.curCmd.ActionTrig = 0
	rc.curCmd.JumpMode = 0
	if body.Engaged {
		// Never engage with TargetState=0 (islock=1 sits Beni down) or paused
		rc.curCmd.PauseFlag = false
		if rc.curCmd.TargetState == 0 {
			rc.curCmd.TargetState = 3
		}
		if rc.curCmd.Height < 0.15 {
			rc.curCmd.Height = 0.337
		}
	} else {
		rc.curCmd.VelX = 0
		rc.curCmd.VelY = 0
		rc.curCmd.YawRate = 0
		if rc.stdin != nil {
			rc.sendOnceLocked(rc.curCmd)
		}
		rc.stopProcLocked(rc.stopGrace)
	}
	ts := rc.curCmd.TargetState
	rc.mu.Unlock()
	writeJSON(w, map[string]any{"engaged": body.Engaged, "target_state": ts})
}

func (rc *RemoteController) HandleCmd(w http.ResponseWriter, r *http.Request) {
	var c CtrlCmdInput
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Safety clamps
	clamp := func(v, lim float32) float32 {
		if v > lim {
			return lim
		}
		if v < -lim {
			return -lim
		}
		return v
	}
	c.VelX = clamp(c.VelX, 1.0)
	c.VelY = clamp(c.VelY, 1.0)
	c.YawRate = clamp(c.YawRate, 1.0)
	c.PitchAngle = clamp(c.PitchAngle, 0.35)
	c.RollAngle = clamp(c.RollAngle, 0.35)
	c.GimbalPitch = clamp(c.GimbalPitch, 1.0)
	c.GimbalYaw = clamp(c.GimbalYaw, 1.0)
	if c.Height < 0.11 {
		c.Height = 0.11
	}
	if c.Height > 0.55 {
		c.Height = 0.55
	}
	if c.LocoProfile > 2 {
		c.LocoProfile = 2
	}
	if c.NavFlag > 2 {
		c.NavFlag = 2
	}

	now := time.Now()
	rc.mu.Lock()
	wantJump := c.ActionTrig != 0
	wantJumpMode := c.JumpMode
	c.ActionTrig = 0
	c.JumpMode = 0
	rc.curCmd = c
	rc.lastBeat = now
	jumpAccepted := false
	if wantJump {
		jumpAccepted = rc.triggerJumpLocked(now, wantJumpMode)
	}
	engaged := rc.engaged
	rc.mu.Unlock()
	writeJSON(w, map[string]any{"ok": true, "engaged": engaged, "jump_accepted": jumpAccepted})
}

func (rc *RemoteController) HandleEStop(w http.ResponseWriter, r *http.Request) {
	rc.mu.Lock()
	rc.jumpHoldLeft = 0
	rc.jumpHoldMode = 0
	rc.curCmd = CtrlCmdInput{Height: 0.11, LocoProfile: 1, TargetState: 0, PauseFlag: true}
	for i := 0; i < 3; i++ {
		rc.sendOnceLocked(rc.curCmd)
		time.Sleep(15 * time.Millisecond)
	}
	rc.engaged = false
	rc.stopProcLocked(rc.stopGrace)
	rc.mu.Unlock()
	writeJSON(w, map[string]any{"estop": true, "engaged": false})
}

var restartCameraCmd = func() *exec.Cmd {
	return exec.Command("/usr/bin/mdctl.sh", "restart", "md_camera")
}

func makeRestartCameraHandler(live *LiveEngine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cmd := restartCameraCmd()
		out, err := cmd.CombinedOutput()
		if err != nil {
			http.Error(w, string(out)+": "+err.Error(), http.StatusInternalServerError)
			return
		}
		if live != nil {
			live.ResetRings()
		}
		writeJSON(w, map[string]any{"ok": true, "output": string(out)})
	}
}

const deskModeBin = "/blackbox/opt/bin/desk-mode"

var deskModeMu sync.Mutex

func handleDeskModeGet(w http.ResponseWriter, r *http.Request) {
	_, err := os.Stat(deskModeBin)
	available := err == nil
	mode := readDeskModeState()
	statusText := ""
	if available {
		if out, err := exec.Command(deskModeBin, "status").CombinedOutput(); err == nil {
			statusText = string(out)
		}
	}
	writeJSON(w, map[string]any{
		"available":   available,
		"mode":        mode,
		"status_text": statusText,
	})
}

func makeDeskModePostHandler(rc *RemoteController, live *LiveEngine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(deskModeBin); err != nil {
			http.Error(w, "desk-mode script not installed at "+deskModeBin, http.StatusNotFound)
			return
		}
		var body struct {
			Mode string `json:"mode"` // "full"|"off", "standard"|"on", "deep"
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var args []string
		switch body.Mode {
		case "off", "full":
			args = []string{"off"}
		case "on", "standard":
			args = []string{"on"}
		case "deep":
			args = []string{"on", "--deep"}
		default:
			http.Error(w, "mode must be 'full'/'off', 'standard'/'on', or 'deep'", http.StatusBadRequest)
			return
		}

		deskModeMu.Lock()
		defer deskModeMu.Unlock()

		// Disarm RC cleanly before entering low-power desk mode
		if args[0] == "on" && rc != nil {
			rc.mu.Lock()
			rc.engaged = false
			rc.jumpHoldLeft = 0
			rc.jumpHoldMode = 0
			rc.curCmd.VelX, rc.curCmd.VelY, rc.curCmd.YawRate = 0, 0, 0
			rc.curCmd.ActionTrig = 0
			rc.curCmd.JumpMode = 0
			if rc.stdin != nil {
				rc.sendOnceLocked(rc.curCmd)
			}
			rc.stopProcLocked(rc.stopGrace)
			rc.mu.Unlock()
		}

		cmd := exec.Command(deskModeBin, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			http.Error(w, string(out)+": "+err.Error(), http.StatusInternalServerError)
			return
		}

		if live != nil {
			live.ResetRings()
		}
		writeJSON(w, map[string]any{
			"ok":     true,
			"mode":   readDeskModeState(),
			"output": string(out),
		})
	}
}
