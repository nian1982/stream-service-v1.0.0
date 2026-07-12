package capture

import (
	"fmt"
	"sync"
	"time"

	"streamserver/internal/domain/camera"
	"streamserver/internal/domain/stream"
)

// Runner is the port (interface) that infrastructure implements to actually
// start/stop a capture+encode+segment pipeline for a given camera. The
// application layer depends only on this abstraction, never on ffmpeg
// directly — per Clean Architecture, dependencies point inward.
type Runner interface {
	// Start begins capturing from cam, encoding, and writing HLS segments
	// under outputDir, according to cfg. Must be safe to call again after
	// Stop (e.g. after a camera switch).
	Start(cam camera.Camera, cfg stream.Config, outputDir string) error
	Stop() error
	IsRunning() bool
	// LastError returns diagnostic output (e.g. ffmpeg's own log tail) from
	// the last time the process exited unexpectedly. May be empty.
	LastError() string
}

// CameraRepository is the port for discovering available cameras. Kept
// separate from Runner so swapping "how we find cameras" never touches
// "how we run ffmpeg".
type CameraRepository interface {
	List() ([]camera.Camera, error)
	Get(id string) (camera.Camera, error)
}

// Service is the single use case: manage the lifecycle of one VideoStream.
// Kept intentionally single-stream for this validation build; nothing here
// prevents multiple Services (one per stream/camera) later.
type Service struct {
	mu     sync.Mutex
	runner Runner
	cams   CameraRepository
	stream stream.VideoStream
	outDir string
}

func NewService(runner Runner, cams CameraRepository, outDir string) *Service {
	return &Service{
		runner: runner,
		cams:   cams,
		outDir: outDir,
		stream: stream.VideoStream{
			ID:     "default",
			Status: stream.StatusStopped,
			Config: stream.DefaultConfig(),
		},
	}
}

func (s *Service) Start(cameraID string, cfg *stream.Config) (stream.VideoStream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cam, err := s.cams.Get(cameraID)
	if err != nil {
		return s.stream, fmt.Errorf("camera not found: %w", err)
	}

	if cfg != nil {
		s.stream.Config = *cfg
	}

	if err := s.runner.Start(cam, s.stream.Config, s.outDir); err != nil {
		s.stream.Status = stream.StatusError
		s.stream.Error = err.Error()
		return s.stream, err
	}

	s.stream.CameraID = cam.ID
	s.stream.Status = stream.StatusRunning
	s.stream.StartedAt = time.Now()
	s.stream.Error = ""
	return s.stream, nil
}

func (s *Service) Stop() (stream.VideoStream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.runner.Stop(); err != nil {
		return s.stream, err
	}
	s.stream.Status = stream.StatusStopped
	return s.stream, nil
}

// SwitchCamera is the "cambiar de cámara fácilmente" requirement: stop the
// current pipeline and immediately restart it against the new camera,
// keeping the same stream config (segment length, DVR window).
func (s *Service) SwitchCamera(cameraID string) (stream.VideoStream, error) {
	s.mu.Lock()
	wasRunning := s.stream.Status == stream.StatusRunning
	cfg := s.stream.Config
	s.mu.Unlock()

	if wasRunning {
		if _, err := s.Stop(); err != nil {
			return s.Status(), err
		}
	}
	return s.Start(cameraID, &cfg)
}

func (s *Service) Status() stream.VideoStream {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Reconcile with reality: if we think we're running but the ffmpeg
	// process has actually died (bad device, camera unplugged, etc.),
	// reflect that instead of lying to the client.
	if s.stream.Status == stream.StatusRunning && !s.runner.IsRunning() {
		s.stream.Status = stream.StatusError
		if msg := s.runner.LastError(); msg != "" {
			s.stream.Error = msg
		} else {
			s.stream.Error = "el proceso de captura terminó inesperadamente (revisar ffmpeg.log)"
		}
	}
	return s.stream
}

func (s *Service) Cameras() ([]camera.Camera, error) {
	return s.cams.List()
}
