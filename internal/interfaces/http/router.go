package http

import (
	"encoding/json"
	"log"
	"net/http"

	"streamserver/internal/application/capture"
	"streamserver/internal/domain/stream"
)

type Server struct {
	capture *capture.Service
	hlsDir  string
	webDir  string
}

func NewServer(cap *capture.Service, hlsDir, webDir string) *Server {
	return &Server{capture: cap, hlsDir: hlsDir, webDir: webDir}
}

func (s *Server) Router() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/cameras", s.handleCameras)
	mux.HandleFunc("/api/stream/start", s.handleStart)
	mux.HandleFunc("/api/stream/stop", s.handleStop)
	mux.HandleFunc("/api/stream/switch", s.handleSwitch)
	mux.HandleFunc("/api/stream/status", s.handleStatus)

	// Serve HLS output (playlist.m3u8 + segmentNNNN.ts) directly.
	mux.Handle("/hls/", noCacheHeaders(http.StripPrefix("/hls/", http.FileServer(http.Dir(s.hlsDir)))))

	// Serve the simple validation frontend.
	mux.Handle("/", http.FileServer(http.Dir(s.webDir)))

	return withCORS(withLogging(mux))
}

func (s *Server) handleCameras(w http.ResponseWriter, r *http.Request) {
	cams, err := s.capture.Cameras()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cams)
}

type startRequest struct {
	CameraID string         `json:"camera_id"`
	Config   *stream.Config `json:"config,omitempty"`
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errMethod)
		return
	}
	var req startRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	st, err := s.capture.Start(req.CameraID, req.Config)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errMethod)
		return
	}
	st, err := s.capture.Stop()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, errMethod)
		return
	}
	var req startRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	st, err := s.capture.SwitchCamera(req.CameraID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.capture.Status())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

var errMethod = &methodError{}

type methodError struct{}

func (*methodError) Error() string { return "method not allowed" }

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func noCacheHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// HLS playlists/segments must never be cached by the browser or the
		// player will get stuck showing stale live edges.
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		next.ServeHTTP(w, r)
	})
}
