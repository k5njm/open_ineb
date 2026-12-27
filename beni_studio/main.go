package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", ":8090", "HTTP listen address (e.g. :8090)")
	stereoFPS := flag.Int("stereo-fps", 8, "Stereo L/R target FPS when watched (1..20)")
	depthFPS := flag.Int("depth-fps", 5, "Depth map target FPS (1..15)")
	overlayHz := flag.Int("overlay-hz", 20, "HUD overlay ring polling rate in Hz")
	flag.Parse()

	live := NewLiveEngine(*stereoFPS, *depthFPS, *overlayHz)
	live.Start()
	defer live.Stop()

	rc := NewRemoteController()
	defer rc.Stop()

	leds := NewLedController(NewLedStore(ledDefaultDir))
	defer leds.Stop()

	mux := http.NewServeMux()

	// Embedded single-page UI
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		data, err := webFS.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})

	// Live streams, snapshots & SSE telemetry
	mux.HandleFunc("/stream/front", live.front.ServeMJPEG)
	mux.HandleFunc("/stream/left", live.left.ServeMJPEG)
	mux.HandleFunc("/stream/right", live.right.ServeMJPEG)
	mux.HandleFunc("/stream/depth", live.depth.ServeMJPEG)
	mux.HandleFunc("/api/events", live.ServeSSE)
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, live.SnapshotState())
	})
	mux.HandleFunc("/api/depth/raw", live.ServeDepthRaw)
	mux.HandleFunc("/snap/", func(w http.ResponseWriter, r *http.Request) {
		cam := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/snap/"), ".jpg")
		var h *FrameHub
		switch cam {
		case "front":
			h = live.front
		case "left":
			h = live.left
		case "right":
			h = live.right
		case "depth":
			h = live.depth
		default:
			http.NotFound(w, r)
			return
		}
		jpg := h.Snapshot()
		if len(jpg) == 0 {
			http.Error(w, "no frame yet (open stream first)", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(jpg)
	})

	// Sorties / Blackbox playback / Download / Storage cleanup
	mux.HandleFunc("/api/sorties", handleListSorties)
	mux.HandleFunc("/api/sorties/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/sorties/")
		parts := strings.SplitN(rest, "/", 3)
		id := parts[0]
		if len(parts) == 1 {
			if r.Method == http.MethodDelete {
				handleSortieDelete(w, r, id)
				return
			}
			http.NotFound(w, r)
			return
		}
		switch parts[1] {
		case "download":
			handleSortieDownloadTarGz(w, r, id)
		case "files":
			handleSortieFiles(w, r, id)
		case "file":
			if len(parts) < 3 {
				http.Error(w, "missing file path", http.StatusBadRequest)
				return
			}
			handleSortieFileGet(w, r, id, parts[2])
		case "replay":
			if len(parts) < 3 {
				http.NotFound(w, r)
				return
			}
			switch parts[2] {
			case "summary":
				handleSortieReplaySummary(w, r, id)
			case "frame":
				handleSortieReplayFrame(w, r, id)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/api/storage/clean-firmware", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		handleCleanFirmwareCache(w, r)
	})

	// Media Manager (DCIM, Audio, Uploads, Speaker playback)
	mux.HandleFunc("/api/media", handleMediaList)
	mux.HandleFunc("/api/media/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		handleMediaUpload(w, r)
	})
	mux.HandleFunc("/api/media/file/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/media/file/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			handleMediaFileGet(w, r, parts[0], parts[1])
		case http.MethodDelete:
			handleMediaDelete(w, r, parts[0], parts[1])
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/audio/play", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		handleAudioPlay(w, r)
	})

	// Web Remote Control & System helpers
	mux.HandleFunc("/api/ctrl/engage", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		rc.HandleEngage(w, r)
	})
	mux.HandleFunc("/api/ctrl/cmd", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		rc.HandleCmd(w, r)
	})
	mux.HandleFunc("/api/ctrl/estop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		rc.HandleEStop(w, r)
	})
	mux.HandleFunc("/api/system/restart-camera", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		handleRestartCamera(w, r)
	})
	deskPost := makeDeskModePostHandler(rc, live)
	mux.HandleFunc("/api/system/desk-mode", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			handleDeskModeGet(w, r)
		case http.MethodPost:
			deskPost(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// Eye LED Animation Editor, Safe CSV Store & Live /cmd/led/ctrl_oneway Controller
	mux.HandleFunc("/api/leds/status", leds.HandleStatus)
	mux.HandleFunc("/api/leds/files", leds.HandleFiles)
	mux.HandleFunc("/api/leds/live", leds.HandleLiveHold)
	mux.HandleFunc("/api/leds/play", leds.HandleLivePlay)
	mux.HandleFunc("/api/leds/effect", leds.HandleEffect)
	mux.HandleFunc("/api/leds/stop", leds.HandleStop)
	mux.HandleFunc("/api/leds/restore/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/leds/restore/")
		leds.HandleRestore(w, r, name)
	})
	mux.HandleFunc("/api/leds/file/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/leds/file/")
		leds.HandleFile(w, r, name)
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Printf("[beni-studio] shutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	log.Printf("[beni-studio] listening on http://0.0.0.0%s (stereo=%dfps depth=%dfps overlay=%dHz)", *addr, *stereoFPS, *depthFPS, *overlayHz)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[beni-studio] server error: %v", err)
	}
}
