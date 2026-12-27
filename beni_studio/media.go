package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var mediaAreas = map[string]string{
	"dcim":    "/mnt/internal/DCIM/100MONDO",
	"audio":   "/mnt/internal/audio",
	"uploads": "/mnt/internal/uploads",
}

type MediaEntry struct {
	Area        string `json:"area"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // video, photo, audio, file
	SizeBytes   int64  `json:"size_bytes"`
	ModTime     string `json:"mod_time"`
	HasThumb    bool   `json:"has_thumb"`
	ThumbName   string `json:"thumb_name,omitempty"`
	PreviewName string `json:"preview_name,omitempty"`
}

func validateMediaFilename(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return fmt.Errorf("invalid filename")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("filename contains control characters")
		}
		switch r {
		case '<', '>', '"', '\'', '`':
			return fmt.Errorf("filename contains forbidden character %q", r)
		}
	}
	return nil
}

func safeMediaPath(area, name string) (string, error) {
	root, ok := mediaAreas[area]
	if !ok {
		return "", fmt.Errorf("unknown media area")
	}
	if err := validateMediaFilename(name); err != nil {
		return "", err
	}
	base := filepath.Base(name)
	if base != name {
		return "", fmt.Errorf("invalid filename")
	}
	return filepath.Join(root, base), nil
}

func classifyExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".mp4", ".mov", ".mkv", ".lrv":
		return "video"
	case ".jpg", ".jpeg", ".png", ".webp":
		return "photo"
	case ".wav", ".mp3", ".ogg", ".flac", ".opus":
		return "audio"
	default:
		return "file"
	}
}

func handleMediaList(w http.ResponseWriter, r *http.Request) {
	_ = os.MkdirAll(mediaAreas["uploads"], 0755)

	var items []MediaEntry
	// 1. DCIM recordings & photos (group companion .lrv/.thm/.origin.json under main .mp4/.jpg)
	dcimDir := mediaAreas["dcim"]
	if entries, err := os.ReadDir(dcimDir); err == nil {
		present := make(map[string]os.DirEntry, len(entries))
		for _, e := range entries {
			if !e.IsDir() {
				present[e.Name()] = e
			}
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if ext == ".lrv" || ext == ".thm" || strings.HasSuffix(strings.ToLower(name), ".origin.json") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			item := MediaEntry{
				Area:      "dcim",
				Name:      name,
				Kind:      classifyExt(name),
				SizeBytes: info.Size(),
				ModTime:   info.ModTime().Format("2006-01-02 15:04:05"),
			}
			if _, ok := present[stem+".thm"]; ok {
				item.HasThumb = true
				item.ThumbName = stem + ".thm"
			} else if item.Kind == "photo" {
				item.HasThumb = true
				item.ThumbName = name
			}
			if _, ok := present[stem+".lrv"]; ok {
				item.PreviewName = stem + ".lrv"
			}
			items = append(items, item)
		}
	}

	// 2. Audio & Uploads
	for _, area := range []string{"audio", "uploads"} {
		dir := mediaAreas[area]
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			items = append(items, MediaEntry{
				Area:      area,
				Name:      e.Name(),
				Kind:      classifyExt(e.Name()),
				SizeBytes: info.Size(),
				ModTime:   info.ModTime().Format("2006-01-02 15:04:05"),
			})
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].ModTime > items[j].ModTime })

	// Built-in EN-US voice prompts for quick soundboard testing
	var voiceClips []string
	if matches, err := filepath.Glob("/md/etc/voice_packages/EN-US/*/*.wav"); err == nil {
		sort.Strings(matches)
		for _, m := range matches {
			rel, _ := filepath.Rel("/md/etc/voice_packages/EN-US", m)
			voiceClips = append(voiceClips, rel)
		}
	}

	writeJSON(w, map[string]any{
		"items":       items,
		"voice_clips": voiceClips,
		"internal_gb": readDiskGB("/mnt/internal"),
	})
}

func handleMediaFileGet(w http.ResponseWriter, r *http.Request, area, name string) {
	full, err := safeMediaPath(area, name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.HasSuffix(strings.ToLower(name), ".thm") {
		w.Header().Set("Content-Type", "image/jpeg")
	} else if strings.HasSuffix(strings.ToLower(name), ".lrv") {
		w.Header().Set("Content-Type", "video/mp4")
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(full)))
	}
	http.ServeFile(w, r, full)
}

func handleMediaUpload(w http.ResponseWriter, r *http.Request) {
	area := r.URL.Query().Get("area")
	if area == "" {
		area = "uploads"
	}
	root, ok := mediaAreas[area]
	if !ok {
		http.Error(w, "invalid area (use uploads, audio, or dcim)", http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(root, 0755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "expected multipart/form-data: "+err.Error(), http.StatusBadRequest)
		return
	}
	var uploaded []map[string]any
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rawName := strings.TrimSpace(part.FileName())
		if rawName == "" {
			_ = part.Close()
			continue
		}
		fname := filepath.Base(rawName)
		if err := validateMediaFilename(fname); err != nil {
			_ = part.Close()
			http.Error(w, "invalid upload filename: "+err.Error(), http.StatusBadRequest)
			return
		}
		dest := filepath.Join(root, fname)
		out, err := os.Create(dest)
		if err != nil {
			_ = part.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		n, copyErr := io.Copy(out, part)
		_ = out.Close()
		_ = part.Close()
		if copyErr != nil {
			_ = os.Remove(dest)
			http.Error(w, copyErr.Error(), http.StatusInternalServerError)
			return
		}
		uploaded = append(uploaded, map[string]any{"area": area, "name": fname, "size_bytes": n})
	}
	writeJSON(w, map[string]any{"uploaded": uploaded})
}

func handleMediaDelete(w http.ResponseWriter, r *http.Request, area, name string) {
	full, err := safeMediaPath(area, name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.Remove(full); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	// Clean companion files for DCIM recordings
	if area == "dcim" {
		stem := strings.TrimSuffix(full, filepath.Ext(full))
		for _, suffix := range []string{".lrv", ".thm", ".origin.json"} {
			_ = os.Remove(stem + suffix)
		}
	}
	writeJSON(w, map[string]any{"deleted": name, "area": area})
}

func handleAudioPlay(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source") // "voice" or "audio" or "uploads"
	name := r.URL.Query().Get("name")
	var target string
	if source == "voice" {
		clean := filepath.Clean("/" + name)
		target = filepath.Join("/md/etc/voice_packages/EN-US", clean)
		if !strings.HasPrefix(target, "/md/etc/voice_packages/EN-US/") {
			http.Error(w, "invalid voice path", http.StatusBadRequest)
			return
		}
	} else {
		if source == "" {
			source = "audio"
		}
		p, err := safeMediaPath(source, name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		target = p
	}
	if _, err := os.Stat(target); err != nil {
		http.Error(w, "audio file not found", http.StatusNotFound)
		return
	}
	go func() {
		_ = playWavOnBeniSpeaker(target)
	}()
	writeJSON(w, map[string]any{"playing": filepath.Base(target)})
}
