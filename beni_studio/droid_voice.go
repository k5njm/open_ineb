package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Pure-Go Star Wars astromech procedural voice synthesizer (24 kHz mono s16le WAV).
// Adapted from saphid/beni-lab (beni-droid/src/beni_droid/droid_voice.py,
// https://github.com/saphid/beni-lab):
//
//	MIT License
//
//	Copyright (c) 2026 saphid and beni-lab contributors
//
//	Permission is hereby granted, free of charge, to any person obtaining a copy
//	of this software and associated documentation files (the "Software"), to deal
//	in the Software without restriction, including without limitation the rights
//	to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
//	copies of the Software, and to permit persons to whom the Software is
//	furnished to do so, subject to the following conditions:
//
//	The above copyright notice and this permission notice shall be included in all
//	copies or substantial portions of the Software.
//
//	THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
//	IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
//	FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
//	AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
//	LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
//	OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
//	SOFTWARE.

const droidSampleRate = 24000

type droidPersona struct {
	Name     string  `json:"id"`
	Label    string  `json:"label"`
	PitchMul float64 `json:"pitch_mul"`
	FMScale  float64 `json:"fm_scale"`
	RingMix  float64 `json:"ring_mix"`
	Speed    float64 `json:"speed"`
}

var droidPersonas = map[string]droidPersona{
	"astromech": {Name: "astromech", Label: "Astromech (R2)", PitchMul: 1.00, FMScale: 1.00, RingMix: 0.14, Speed: 1.00},
	"bd1":       {Name: "bd1", Label: "BD-1", PitchMul: 1.28, FMScale: 1.15, RingMix: 0.09, Speed: 1.12},
	"chopper":   {Name: "chopper", Label: "Chopper", PitchMul: 0.78, FMScale: 1.35, RingMix: 0.28, Speed: 1.06},
}

type DroidStyleInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
}

var droidStyleList = []DroidStyleInfo{
	{ID: "affirmative", Label: "Affirmative", Color: "#28eba0"},
	{ID: "happy", Label: "Happy", Color: "#ffd232"},
	{ID: "excited", Label: "Excited", Color: "#ffb41e"},
	{ID: "curious", Label: "Curious", Color: "#32e1ff"},
	{ID: "playful", Label: "Playful", Color: "#ff5ad2"},
	{ID: "giggle", Label: "Giggle", Color: "#ff6eb4"},
	{ID: "alert", Label: "Alert", Color: "#ff371e"},
	{ID: "sad", Label: "Sad", Color: "#3c64ff"},
	{ID: "sleepy", Label: "Sleepy", Color: "#4b46be"},
	{ID: "smug", Label: "Smug", Color: "#ffc828"},
	{ID: "indignant", Label: "Indignant", Color: "#ff5f2d"},
	{ID: "grumble", Label: "Grumble", Color: "#eb7828"},
	{ID: "purr", Label: "Purr", Color: "#ff7dbe"},
	{ID: "greet", Label: "Greet", Color: "#3cffaf"},
	{ID: "negative", Label: "Negative", Color: "#ff2d0f"},
	{ID: "fanfare", Label: "Fanfare", Color: "#ffc314"},
	{ID: "listening", Label: "Listening", Color: "#00f0d2"},
	{ID: "thinking", Label: "Thinking", Color: "#a06eff"},
	{ID: "scared", Label: "Scared", Color: "#dc46ff"},
	{ID: "suspicious", Label: "Suspicious", Color: "#50d2ff"},
	{ID: "sheepish", Label: "Sheepish", Color: "#af82ff"},
}

type droidNote struct {
	durS       float64
	fStart     float64
	fEnd       float64
	gapS       float64
	curve      float64
	fmRate     float64
	fmDepth    float64
	ringHz     float64
	ringMix    float64
	brightness float64
	amp        float64
	chatter    float64
}

func synthDroidSyllable(sr int, n droidNote) []float64 {
	count := int(math.Round(n.durS * float64(sr)))
	if count < 48 {
		count = 48
	}
	invSR := 1.0 / float64(sr)
	invDur := 1.0 / math.Max(n.durS, 1e-4)
	f0 := math.Max(n.fStart, 40.0)
	ratio := math.Max(n.fEnd, 40.0) / f0
	curve := n.curve
	if curve <= 0 {
		curve = 1.0
	}
	brightness := n.brightness
	if brightness <= 0 {
		brightness = 0.45
	}
	amp := n.amp
	if amp <= 0 {
		amp = 0.90
	}

	const twoPi = 2.0 * math.Pi
	attN := int(0.008 * float64(sr))
	if attN < 1 {
		attN = 1
	}
	if attN > count/3 {
		attN = maxInt(1, count/3)
	}
	relN := int(0.018 * float64(sr))
	if relN < 1 {
		relN = 1
	}
	if relN > count/2 {
		relN = maxInt(1, count/2)
	}
	relStart := count - relN

	b2 := brightness * 0.36
	b3 := brightness * 0.16
	hasFM := n.fmRate > 0 && n.fmDepth > 0
	hasRing := n.ringHz > 0 && n.ringMix > 0
	hasChatter := n.chatter > 0

	out := make([]float64, count)
	phase := 0.0
	for i := 0; i < count; i++ {
		t := float64(i) * invSR
		u := t * invDur
		if u > 1.0 {
			u = 1.0
		}
		freq := f0 * math.Pow(ratio, math.Pow(u, curve))
		if hasFM {
			freq *= 1.0 + n.fmDepth*math.Sin(twoPi*n.fmRate*t)
		}
		phase += twoPi * freq * invSR

		sig := math.Sin(phase) + b2*math.Sin(2.0*phase+0.3) + b3*math.Sin(3.0*phase)
		if hasRing {
			carrier := math.Sin(twoPi * n.ringHz * t)
			sig = (1.0-n.ringMix)*sig + n.ringMix*(sig*carrier*1.4)
		}
		if hasChatter {
			sig *= 0.65 + 0.35*math.Sin(twoPi*n.chatter*t)
		}

		env := 1.0
		if i < attN {
			env = float64(i) / float64(attN)
		} else if i >= relStart {
			if relN > 1 {
				env = float64(count-1-i) / float64(relN-1)
			} else {
				env = 0
			}
		}
		out[i] = math.Tanh(sig*1.05) * env * amp
	}
	return out
}

func encodeMonoPCM16WAV(pcm []int16, sampleRate int) []byte {
	dataBytes := uint32(len(pcm) * 2)
	buf := bytes.NewBuffer(make([]byte, 0, 44+int(dataBytes)))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataBytes))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))               // PCM chunk size
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))                // PCM format
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))                // mono
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))       // sample rate
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2))     // byte rate
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))                // block align
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))               // bits per sample
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataBytes)
	for _, s := range pcm {
		_ = binary.Write(buf, binary.LittleEndian, s)
	}
	return buf.Bytes()
}

var droidSynthCounter uint64

// SynthesizeDroidWAV renders a 24 kHz mono 16-bit PCM WAV utterance for the given
// Star Wars droid style and persona. Returns WAV bytes, duration in seconds, and canonical style/persona.
func SynthesizeDroidWAV(style, persona string, volume float64, seed *int64) (wav []byte, durS float64, usedStyle, usedPersona string) {
	styleKey := strings.ToLower(strings.TrimSpace(style))
	if styleKey == "owner_greet" {
		styleKey = "greet"
	}
	validStyle := false
	for _, st := range droidStyleList {
		if st.ID == styleKey {
			validStyle = true
			break
		}
	}
	if !validStyle {
		styleKey = "affirmative"
	}

	personaKey := strings.ToLower(strings.TrimSpace(persona))
	p, ok := droidPersonas[personaKey]
	if !ok {
		personaKey = "astromech"
		p = droidPersonas["astromech"]
	}

	var rng *rand.Rand
	if seed != nil {
		rng = rand.New(rand.NewSource(*seed))
	} else {
		cnt := atomic.AddUint64(&droidSynthCounter, 1)
		rng = rand.New(rand.NewSource(int64(cnt*2654435761) ^ time.Now().UnixNano()))
	}
	randRange := func(lo, hi float64) float64 {
		return lo + rng.Float64()*(hi-lo)
	}

	pm := p.PitchMul * randRange(0.95, 1.06)
	fmS := p.FMScale
	rm := p.RingMix
	spd := p.Speed
	sr := droidSampleRate

	var notes []droidNote
	switch styleKey {
	case "listening":
		notes = []droidNote{
			{durS: 0.065, fStart: 980 * pm, fEnd: 1480 * pm, gapS: 0.022, brightness: 0.45, amp: 0.85},
			{durS: 0.095, fStart: 1480 * pm, fEnd: 2180 * pm, gapS: 0.018, curve: 1.35, fmRate: 18, fmDepth: 0.05 * fmS, brightness: 0.55, amp: 0.90},
		}
	case "negative":
		notes = []droidNote{
			{durS: 0.105, fStart: 640 * pm, fEnd: 420 * pm, gapS: 0.032, ringHz: 180, ringMix: rm * 1.6, brightness: 0.40, amp: 0.90},
			{durS: 0.165, fStart: 430 * pm, fEnd: 230 * pm, gapS: 0.022, curve: 0.85, fmRate: 24, fmDepth: 0.08 * fmS, ringHz: 140, ringMix: rm * 1.5, brightness: 0.35, amp: 0.88},
		}
	case "thinking":
		notes = []droidNote{
			{durS: 0.045, fStart: 920 * pm, fEnd: 1180 * pm, gapS: 0.025, brightness: 0.30, amp: 0.55},
			{durS: 0.050, fStart: 1280 * pm, fEnd: 1080 * pm, gapS: 0.015, brightness: 0.30, amp: 0.50},
		}
	case "affirmative":
		notes = []droidNote{
			{durS: 0.070, fStart: 980 * pm, fEnd: 1420 * pm, gapS: 0.024, brightness: 0.45, ringHz: 240, ringMix: rm},
			{durS: 0.060, fStart: 1520 * pm, fEnd: 1220 * pm, gapS: 0.022, brightness: 0.40},
			{durS: 0.095, fStart: 1340 * pm, fEnd: 2050 * pm, gapS: 0.020, fmRate: 24, fmDepth: 0.06 * fmS, brightness: 0.55},
		}
	case "happy":
		notes = []droidNote{
			{durS: 0.065, fStart: 880 * pm, fEnd: 1240 * pm, gapS: 0.020, brightness: 0.45},
			{durS: 0.060, fStart: 1320 * pm, fEnd: 1760 * pm, gapS: 0.018, brightness: 0.55, ringHz: 310, ringMix: rm},
			{durS: 0.055, fStart: 1650 * pm, fEnd: 1480 * pm, gapS: 0.020, brightness: 0.40},
			{durS: 0.115, fStart: 1540 * pm, fEnd: 2420 * pm, gapS: 0.020, fmRate: 32, fmDepth: 0.08 * fmS, chatter: 26, brightness: 0.60},
		}
	case "excited":
		notes = []droidNote{
			{durS: 0.055, fStart: 1100 * pm, fEnd: 1950 * pm, gapS: 0.014, brightness: 0.60},
			{durS: 0.050, fStart: 1850 * pm, fEnd: 2680 * pm, gapS: 0.014, fmRate: 38, fmDepth: 0.09 * fmS, brightness: 0.65},
			{durS: 0.055, fStart: 1500 * pm, fEnd: 2350 * pm, gapS: 0.016, ringHz: 380, ringMix: rm * 1.2, brightness: 0.60},
			{durS: 0.125, fStart: 1900 * pm, fEnd: 3150 * pm, gapS: 0.018, fmRate: 42, fmDepth: 0.11 * fmS, chatter: 32, brightness: 0.70},
		}
	case "fanfare":
		notes = []droidNote{
			{durS: 0.075, fStart: 1050 * pm, fEnd: 1580 * pm, gapS: 0.022, brightness: 0.55},
			{durS: 0.070, fStart: 1580 * pm, fEnd: 2120 * pm, gapS: 0.022, brightness: 0.60, ringHz: 280, ringMix: rm},
			{durS: 0.065, fStart: 1800 * pm, fEnd: 2400 * pm, gapS: 0.020, brightness: 0.60},
			{durS: 0.165, fStart: 2200 * pm, fEnd: 3050 * pm, gapS: 0.025, fmRate: 28, fmDepth: 0.09 * fmS, chatter: 22, brightness: 0.65},
			{durS: 0.090, fStart: 2650 * pm, fEnd: 1980 * pm, gapS: 0.020, brightness: 0.45},
		}
	case "curious":
		notes = []droidNote{
			{durS: 0.090, fStart: 960 * pm, fEnd: 760 * pm, gapS: 0.025, brightness: 0.35, ringHz: 190, ringMix: rm},
			{durS: 0.065, fStart: 840 * pm, fEnd: 1140 * pm, gapS: 0.022, brightness: 0.45},
			{durS: 0.140, fStart: 1050 * pm, fEnd: 2180 * pm, gapS: 0.020, curve: 1.45, fmRate: 16, fmDepth: 0.05 * fmS, brightness: 0.55},
		}
	case "playful":
		notes = []droidNote{
			{durS: 0.065, fStart: 1450 * pm, fEnd: 980 * pm, gapS: 0.022, brightness: 0.50},
			{durS: 0.060, fStart: 1120 * pm, fEnd: 1920 * pm, gapS: 0.018, fmRate: 28, fmDepth: 0.08 * fmS, brightness: 0.55},
			{durS: 0.085, fStart: 2150 * pm, fEnd: 1380 * pm, gapS: 0.022, ringHz: 320, ringMix: rm, brightness: 0.50},
			{durS: 0.075, fStart: 1520 * pm, fEnd: 2250 * pm, gapS: 0.020, brightness: 0.55},
		}
	case "giggle":
		for i := 0; i < 5; i++ {
			f0 := (1300.0 + float64(i)*160.0 + randRange(-90, 90)) * pm
			notes = append(notes, droidNote{
				durS: 0.048, fStart: f0, fEnd: f0 * 1.38, gapS: 0.016,
				fmRate: 36, fmDepth: 0.07 * fmS, brightness: 0.55,
			})
		}
	case "alert":
		notes = []droidNote{
			{durS: 0.085, fStart: 2100 * pm, fEnd: 1150 * pm, gapS: 0.022, fmRate: 45, fmDepth: 0.12 * fmS, ringHz: 420, ringMix: rm * 1.5, brightness: 0.75},
			{durS: 0.095, fStart: 1850 * pm, fEnd: 880 * pm, gapS: 0.020, fmRate: 40, fmDepth: 0.10 * fmS, ringHz: 360, ringMix: rm * 1.5, brightness: 0.70},
		}
	case "scared":
		notes = []droidNote{
			{durS: 0.075, fStart: 2600 * pm, fEnd: 1900 * pm, gapS: 0.015, fmRate: 52, fmDepth: 0.14 * fmS, brightness: 0.75},
			{durS: 0.150, fStart: 2950 * pm, fEnd: 1450 * pm, gapS: 0.018, fmRate: 58, fmDepth: 0.16 * fmS, chatter: 38, brightness: 0.80},
			{durS: 0.095, fStart: 1750 * pm, fEnd: 920 * pm, gapS: 0.020, fmRate: 34, fmDepth: 0.10 * fmS, brightness: 0.60},
		}
	case "sad":
		notes = []droidNote{
			{durS: 0.130, fStart: 1150 * pm, fEnd: 790 * pm, gapS: 0.035, fmRate: 9, fmDepth: 0.03 * fmS, brightness: 0.25},
			{durS: 0.160, fStart: 780 * pm, fEnd: 480 * pm, gapS: 0.030, curve: 0.85, fmRate: 7, fmDepth: 0.03 * fmS, brightness: 0.20},
			{durS: 0.190, fStart: 520 * pm, fEnd: 310 * pm, gapS: 0.025, brightness: 0.15, amp: 0.75},
		}
	case "sleepy":
		notes = []droidNote{
			{durS: 0.120, fStart: 760 * pm, fEnd: 580 * pm, gapS: 0.040, brightness: 0.18, amp: 0.70},
			{durS: 0.180, fStart: 540 * pm, fEnd: 340 * pm, gapS: 0.030, brightness: 0.14, amp: 0.65},
		}
	case "smug":
		notes = []droidNote{
			{durS: 0.060, fStart: 1120 * pm, fEnd: 1520 * pm, gapS: 0.018, brightness: 0.50},
			{durS: 0.055, fStart: 1620 * pm, fEnd: 1280 * pm, gapS: 0.020, ringHz: 260, ringMix: rm, brightness: 0.45},
			{durS: 0.115, fStart: 1480 * pm, fEnd: 2280 * pm, gapS: 0.018, fmRate: 24, fmDepth: 0.07 * fmS, brightness: 0.60},
			{durS: 0.065, fStart: 2120 * pm, fEnd: 1780 * pm, gapS: 0.018, brightness: 0.45},
		}
	case "indignant":
		notes = []droidNote{
			{durS: 0.070, fStart: 1480 * pm, fEnd: 920 * pm, gapS: 0.018, fmRate: 46, fmDepth: 0.14 * fmS, ringHz: 310, ringMix: rm * 1.6, brightness: 0.70},
			{durS: 0.055, fStart: 1780 * pm, fEnd: 1150 * pm, gapS: 0.016, fmRate: 40, fmDepth: 0.12 * fmS, ringHz: 340, ringMix: rm * 1.5, brightness: 0.68},
			{durS: 0.120, fStart: 880 * pm, fEnd: 520 * pm, gapS: 0.022, fmRate: 26, fmDepth: 0.10 * fmS, chatter: 24, brightness: 0.50},
		}
	case "suspicious":
		notes = []droidNote{
			{durS: 0.095, fStart: 780 * pm, fEnd: 610 * pm, gapS: 0.032, ringHz: 170, ringMix: rm * 1.3, brightness: 0.30, amp: 0.78},
			{durS: 0.125, fStart: 640 * pm, fEnd: 940 * pm, gapS: 0.022, curve: 1.35, fmRate: 14, fmDepth: 0.05 * fmS, brightness: 0.38, amp: 0.80},
		}
	case "sheepish":
		notes = []droidNote{
			{durS: 0.080, fStart: 1180 * pm, fEnd: 860 * pm, gapS: 0.028, brightness: 0.30, amp: 0.72},
			{durS: 0.095, fStart: 820 * pm, fEnd: 580 * pm, gapS: 0.026, fmRate: 12, fmDepth: 0.04 * fmS, brightness: 0.24, amp: 0.68},
			{durS: 0.075, fStart: 620 * pm, fEnd: 740 * pm, gapS: 0.020, brightness: 0.28, amp: 0.62},
		}
	case "grumble":
		notes = []droidNote{
			{durS: 0.085, fStart: 680 * pm, fEnd: 470 * pm, gapS: 0.020, fmRate: 32, fmDepth: 0.11 * fmS, ringHz: 220, ringMix: rm * 1.8, brightness: 0.45},
			{durS: 0.070, fStart: 560 * pm, fEnd: 420 * pm, gapS: 0.025, fmRate: 28, fmDepth: 0.09 * fmS, ringHz: 190, ringMix: rm * 1.6, brightness: 0.40},
			{durS: 0.095, fStart: 760 * pm, fEnd: 1340 * pm, gapS: 0.018, curve: 1.30, brightness: 0.50},
		}
	case "purr":
		notes = []droidNote{
			{durS: 0.140, fStart: 440 * pm, fEnd: 520 * pm, gapS: 0.022, fmRate: 22, fmDepth: 0.06 * fmS, chatter: 18, brightness: 0.22, amp: 0.62},
			{durS: 0.155, fStart: 510 * pm, fEnd: 610 * pm, gapS: 0.020, fmRate: 20, fmDepth: 0.05 * fmS, chatter: 16, brightness: 0.24, amp: 0.58},
		}
	case "greet":
		notes = []droidNote{
			{durS: 0.060, fStart: 1020 * pm, fEnd: 1480 * pm, gapS: 0.016, brightness: 0.52},
			{durS: 0.055, fStart: 1520 * pm, fEnd: 1980 * pm, gapS: 0.016, ringHz: 280, ringMix: rm, brightness: 0.58},
			{durS: 0.065, fStart: 1720 * pm, fEnd: 2380 * pm, gapS: 0.018, fmRate: 30, fmDepth: 0.08 * fmS, brightness: 0.62},
			{durS: 0.130, fStart: 1950 * pm, fEnd: 2860 * pm, gapS: 0.020, fmRate: 36, fmDepth: 0.10 * fmS, chatter: 26, brightness: 0.68},
		}
	}

	samples := make([]float64, int(0.012*float64(sr)))
	for _, n := range notes {
		jitter := randRange(0.96, 1.04)
		nn := n
		nn.durS = n.durS / spd
		nn.fStart = n.fStart * jitter
		nn.fEnd = n.fEnd * jitter
		samples = append(samples, synthDroidSyllable(sr, nn)...)
		gapN := int((n.gapS / spd) * float64(sr))
		if gapN > 0 {
			samples = append(samples, make([]float64, gapN)...)
		}
	}

	peak := 1e-6
	for _, x := range samples {
		if ax := math.Abs(x); ax > peak {
			peak = ax
		}
	}
	vol := clampF64(volume, 0.0, 1.0)
	gain := 0.0
	if vol > 0.001 {
		gain = math.Min(0.95, math.Pow(vol, 2.4))
	}
	scale := (gain / peak) * 32767.0
	pcm := make([]int16, len(samples))
	for i, x := range samples {
		v := math.Round(x * scale)
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		pcm[i] = int16(v)
	}
	return encodeMonoPCM16WAV(pcm, sr), roundN(float64(len(samples))/float64(sr), 3), styleKey, personaKey
}

var droidPlayMu sync.Mutex

func playWavOnBeniSpeaker(path string) error {
	const playerBin = "/md/bin/test_audio_file_player"
	if _, err := os.Stat(playerBin); err == nil {
		cmd := exec.Command(playerBin, "play", "-p", path)
		cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH=/md/lib:/usr/hobot/lib")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), err)
		}
		return nil
	}
	cmd := exec.Command("aplay", "-q", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func handleDroidVoiceStyles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"sample_rate": droidSampleRate,
		"personas": []droidPersona{
			droidPersonas["astromech"],
			droidPersonas["bd1"],
			droidPersonas["chopper"],
		},
		"styles": droidStyleList,
	})
}

func handleDroidVoiceWAV(w http.ResponseWriter, r *http.Request) {
	style := r.URL.Query().Get("style")
	persona := r.URL.Query().Get("persona")
	vol := 0.85
	if vs := r.URL.Query().Get("volume"); vs != "" {
		if parsed, err := strconv.ParseFloat(vs, 64); err == nil {
			vol = parsed
		}
	}
	wav, _, usedStyle, usedPersona := SynthesizeDroidWAV(style, persona, vol, nil)
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", fmt.Sprintf("beni_%s_%s.wav", usedPersona, usedStyle)))
	_, _ = w.Write(wav)
}

func handleDroidVoicePlay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Style   string   `json:"style"`
		Persona string   `json:"persona"`
		Volume  *float64 `json:"volume,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	vol := 0.85
	if body.Volume != nil {
		vol = *body.Volume
	}
	t0 := time.Now()
	wav, durS, usedStyle, usedPersona := SynthesizeDroidWAV(body.Style, body.Persona, vol, nil)
	synthMS := roundN(float64(time.Since(t0).Microseconds())/1000.0, 2)

	const tmpWav = "/tmp/beni_droid.wav"
	go func(data []byte) {
		droidPlayMu.Lock()
		defer droidPlayMu.Unlock()
		if err := os.WriteFile(tmpWav, data, 0644); err != nil {
			return
		}
		_ = playWavOnBeniSpeaker(tmpWav)
	}(wav)

	writeJSON(w, map[string]any{
		"ok":         true,
		"style":      usedStyle,
		"persona":    usedPersona,
		"volume":     roundN(clampF64(vol, 0, 1), 2),
		"duration_s": durS,
		"synth_ms":   synthMS,
		"bytes":      len(wav),
	})
}
