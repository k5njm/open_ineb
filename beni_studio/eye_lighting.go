package main

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"os/exec"
	"sort"
	"time"
)

// Pure-Go room-light luminance measurement and eye brightness adaptation.
// Adapted from saphid/beni-lab (beni-droid/src/beni_droid/eye_lighting.py,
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

// MeasureRoomLuma returns the 10th-90th percentile trimmed mean luminance (0..255)
// from a JPEG camera frame, ignoring bright light fixtures and dark crevices.
func MeasureRoomLuma(jpegBytes []byte) (float64, bool) {
	if len(jpegBytes) < 16 {
		return 0, false
	}
	img, err := jpeg.Decode(bytes.NewReader(jpegBytes))
	if err != nil {
		return 0, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 4 || h < 4 {
		return 0, false
	}
	// Sample a uniform ~96x72 grid for fast, allocation-light luma estimation
	stepX := maxInt(1, w/96)
	stepY := maxInt(1, h/72)
	samples := make([]float64, 0, (w/stepX+1)*(h/stepY+1))
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			// Convert 16-bit [0..65535] -> 8-bit [0..255] Rec.601 luma
			luma := (0.299*float64(r16>>8) + 0.587*float64(g16>>8) + 0.114*float64(b16>>8))
			samples = append(samples, luma)
		}
	}
	if len(samples) < 16 {
		return 0, false
	}
	sort.Float64s(samples)
	loIdx := (len(samples) - 1) * 10 / 100
	hiIdx := (len(samples) - 1) * 90 / 100
	if hiIdx < loIdx {
		loIdx, hiIdx = 0, len(samples)-1
	}
	var sum float64
	count := hiIdx - loIdx + 1
	for i := loIdx; i <= hiIdx; i++ {
		sum += samples[i]
	}
	return sum / float64(count), true
}

// LumaToEyeBrightness maps room luminance (0..255) to comfortable eye LED brightness (0.10..0.95)
// using the piecewise-linear living-room curve from saphid/beni-lab.
func LumaToEyeBrightness(luma float64) float64 {
	x := clampF64(luma, 0.0, 255.0)
	knotsX := []float64{0.0, 20.0, 65.0, 120.0, 195.0, 255.0}
	knotsY := []float64{0.10, 0.10, 0.28, 0.55, 0.95, 0.95}
	for i := 0; i < len(knotsX)-1; i++ {
		if x >= knotsX[i] && x <= knotsX[i+1] {
			span := knotsX[i+1] - knotsX[i]
			if span <= 0 {
				return roundN(knotsY[i], 3)
			}
			t := (x - knotsX[i]) / span
			return roundN(knotsY[i]+t*(knotsY[i+1]-knotsY[i]), 3)
		}
	}
	return 0.95
}

func LumaLabel(luma float64, valid bool) string {
	if !valid {
		return "unknown"
	}
	switch {
	case luma < 35.0:
		return "dark"
	case luma < 80.0:
		return "dim"
	case luma < 155.0:
		return "normal"
	default:
		return "bright"
	}
}

// decodeSingleHevcKeyframeToJPEG decodes one HEVC Annex-B keyframe into a single JPEG
// frame via /md/bin/ffmpeg (used on-demand every ~2.5s only when Auto Eye Dimming is ON
// and no live MJPEG stream is already decoding frames).
func decodeSingleHevcKeyframeToJPEG(nal []byte) []byte {
	if len(nal) < 16 {
		return nil
	}
	ffBin := "/md/bin/ffmpeg"
	if _, err := os.Stat(ffBin); err != nil {
		ffBin = "ffmpeg"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		ffBin,
		"-hide_banner", "-loglevel", "error",
		"-threads", "1", "-thread_type", "slice",
		"-probesize", "32768", "-analyzeduration", "0",
		"-f", "hevc", "-i", "pipe:0",
		"-frames:v", "1", "-an",
		"-f", "image2pipe", "-vcodec", "mjpeg", "-q:v", "10", "pipe:1",
	)
	cmd.Env = append(cmd.Environ(), "LD_LIBRARY_PATH=/md/lib:/usr/hobot/lib")
	cmd.Stdin = bytes.NewReader(nal)
	out, err := cmd.Output()
	if err != nil || len(out) < 64 {
		return nil
	}
	soi := bytes.Index(out, []byte{0xff, 0xd8})
	eoi := bytes.LastIndex(out, []byte{0xff, 0xd9})
	if soi < 0 || eoi <= soi {
		return nil
	}
	return out[soi : eoi+2]
}
