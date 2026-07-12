package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"

	"streamserver/internal/application/capture"
	camerainfra "streamserver/internal/infrastructure/camera"
	"streamserver/internal/infrastructure/ffmpeg"
	httpiface "streamserver/internal/interfaces/http"
)

func main() {
	addr := getenv("ADDR", ":8080")
	hlsDir := getenv("HLS_DIR", "./data/hls")
	webDir := getenv("WEB_DIR", "./web")
	camerasConfig := getenv("CAMERAS_CONFIG", "./cameras.json")

	absHLS, _ := filepath.Abs(hlsDir)
	if err := os.MkdirAll(absHLS, 0o755); err != nil {
		log.Fatalf("cannot create HLS dir: %v", err)
	}

	runner := ffmpeg.New()
	camRepo := camerainfra.NewRepository(camerasConfig)
	captureService := capture.NewService(runner, camRepo, absHLS)

	server := httpiface.NewServer(captureService, absHLS, webDir)

	log.Printf("stream-service escuchando en %s", addr)
	log.Printf("HLS output: %s", absHLS)
	log.Printf("frontend:   http://localhost%s/", addr)
	log.Fatal(http.ListenAndServe(addr, server.Router()))
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
