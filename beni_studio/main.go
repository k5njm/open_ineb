package main

import (
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"flag"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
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

func normalizeOriginHost(scheme, host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if scheme == "http" {
		h = strings.TrimSuffix(h, ":80")
	} else if scheme == "https" {
		h = strings.TrimSuffix(h, ":443")
	}
	return h
}

// isSameOriginRequest blocks cross-site browser requests (CSRF / cross-site WebSockets)
// by validating Sec-Fetch-Site, Origin, and Referer against r.Host.
func isSameOriginRequest(r *http.Request) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" {
		if !strings.EqualFold(sfs, "same-origin") {
			return false
		}
	}
	reqHost := strings.ToLower(strings.TrimSpace(r.Host))
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return false
		}
		if normalizeOriginHost(u.Scheme, u.Host) != normalizeOriginHost(u.Scheme, reqHost) {
			return false
		}
		return true
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		u, err := url.Parse(ref)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return false
		}
		if normalizeOriginHost(u.Scheme, u.Host) != normalizeOriginHost(u.Scheme, reqHost) {
			return false
		}
	}
	return true
}

func requiresJSONContentType(method, path string) bool {
	if method != http.MethodPost && method != http.MethodPut {
		return false
	}
	switch path {
	case "/api/ctrl/engage",
		"/api/ctrl/cmd",
		"/api/system/desk-mode",
		"/api/droid-voice/play",
		"/api/leds/brightness",
		"/api/leds/live",
		"/api/leds/play",
		"/api/leds/effect":
		return true
	}
	return strings.HasPrefix(path, "/api/leds/file/")
}

func csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if !isSameOriginRequest(r) {
				http.Error(w, "cross-origin request forbidden", http.StatusForbidden)
				return
			}
			if requiresJSONContentType(r.Method, r.URL.Path) {
				mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || !strings.EqualFold(mt, "application/json") {
					http.Error(w, "Content-Type: application/json required", http.StatusUnsupportedMediaType)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", ":8090", "HTTP listen address (e.g. :8090)")
	tlsAddr := flag.String("tls-addr", ":8443", "Optional self-signed HTTPS listen address for WebCodecs Secure Context (empty to disable)")
	tlsCert := flag.String("tls-cert", "/tmp/beni-studio-tls.crt", "Cached self-signed TLS cert path")
	tlsKey := flag.String("tls-key", "/tmp/beni-studio-tls.key", "Cached self-signed TLS key path")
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
	leds.SetFrameSampler(live.SampleFrontJPEG)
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

	// Live streams, WebCodecs HEVC WebSocket, snapshots & SSE telemetry
	mux.HandleFunc("/stream/front", live.front.ServeMJPEG)
	mux.HandleFunc("/ws/front/hevc", live.frontHevc.ServeWS)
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
	mux.HandleFunc("/api/droid-voice/styles", handleDroidVoiceStyles)
	mux.HandleFunc("/api/droid-voice/wav", handleDroidVoiceWAV)
	mux.HandleFunc("/api/droid-voice/play", handleDroidVoicePlay)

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
	restartCam := makeRestartCameraHandler(live)
	mux.HandleFunc("/api/system/restart-camera", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		restartCam(w, r)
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
	mux.HandleFunc("/api/leds/brightness", leds.HandleBrightness)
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

	handler := csrfProtect(mux)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	var tlsSrv *http.Server
	if *tlsAddr != "" {
		cert, err := loadOrCreateSelfSignedCert(*tlsCert, *tlsKey)
		if err != nil {
			log.Printf("[beni-studio] TLS cert init failed (HTTPS disabled): %v", err)
		} else {
			if _, port, err := net.SplitHostPort(*tlsAddr); err == nil {
				live.tlsPort = port
			}
			tlsSrv = &http.Server{
				Addr:              *tlsAddr,
				Handler:           handler,
				ReadHeaderTimeout: 10 * time.Second,
				TLSConfig: &tls.Config{
					Certificates: []tls.Certificate{cert},
					MinVersion:   tls.VersionTLS12,
					NextProtos:   []string{"http/1.1"},
				},
				// Disable HTTP/2 so http.Hijacker WebSockets over wss:// work reliably on all browsers
				TLSNextProto: make(map[string]func(*http.Server, *tls.Conn, http.Handler)),
			}
			go func() {
				log.Printf("[beni-studio] listening on https://0.0.0.0%s (self-signed TLS for WebCodecs)", *tlsAddr)
				ln, err := tls.Listen("tcp", *tlsAddr, tlsSrv.TLSConfig)
				if err != nil {
					log.Printf("[beni-studio] TLS listen failed: %v", err)
					return
				}
				if err := tlsSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
					log.Printf("[beni-studio] TLS server error: %v", err)
				}
			}()
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Printf("[beni-studio] shutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if tlsSrv != nil {
			_ = tlsSrv.Shutdown(ctx)
		}
	}()

	log.Printf("[beni-studio] listening on http://0.0.0.0%s (stereo=%dfps depth=%dfps overlay=%dHz)", *addr, *stereoFPS, *depthFPS, *overlayHz)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[beni-studio] server error: %v", err)
	}
}
