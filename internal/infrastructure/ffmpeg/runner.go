package ffmpeg

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"streamserver/internal/domain/camera"
	"streamserver/internal/domain/stream"
)

// Runner drives ffmpeg as the capture+encoder+segmenter described in the
// spec. Instead of reimplementing an H.264 encoder and HLS muxer in Go, we
// delegate that job to ffmpeg (infrastructure detail) and let ffmpeg's own
// `hls` muxer act as the Segmenter + SegmentBuffer + Playlist writer,
// including automatic deletion of old segments (hls_flags delete_segments),
// which is exactly the circular-buffer/DVR behavior the spec calls for.
//
// The domain/application layers never import this package directly — they
// depend on the capture.Runner interface, so this could be swapped for a
// GStreamer-based or native Go implementation later without touching
// anything above it.
type Runner struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	logFile  *os.File
	logPath  string
	running  bool
	playlist string
	lastErr  string
}

func New() *Runner {
	return &Runner{}
}

func (r *Runner) IsRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// LastError returns the tail of ffmpeg's own log output from the last time
// the process exited unexpectedly, so callers don't have to go hunting for
// the log file on disk to understand a failure.
func (r *Runner) LastError() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastErr
}

func (r *Runner) Start(cam camera.Camera, cfg stream.Config, outputDir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.running {
		return fmt.Errorf("runner already running; call Stop first")
	}

	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("creating output dir: %w", err)
	}

	// Clean previous segments/playlist so switching cameras starts a fresh
	// HLS timeline instead of mixing old and new segments.
	matches, _ := filepath.Glob(filepath.Join(outputDir, "*.ts"))
	for _, m := range matches {
		os.Remove(m)
	}
	os.Remove(filepath.Join(outputDir, "playlist.m3u8"))

	playlist := filepath.Join(outputDir, "playlist.m3u8")
	segmentPattern := filepath.Join(outputDir, "segment%08d.ts")

	args := inputArgs(cam)
	args = append(args,
		"-vsync", "cfr",
		"-r", "30",
		// Browsers' MSE H.264 decoders only support 4:2:0 chroma
		// subsampling. Many webcams deliver MJPEG in 4:2:2 (or even 4:4:4),
		// and without this, x264 encodes matching that source format,
		// producing a "High 4:2:2" (or similar) profile that plays fine in
		// ffplay/VLC (which use libavcodec's software decoder) but that no
		// browser can decode via MSE — which is exactly what caused the
		// bufferAppendError.
		"-pix_fmt", "yuv420p",
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-tune", "zerolatency",
		"-g", fmt.Sprintf("%d", cfg.SegmentSeconds*30), // keyframe every segment (assuming ~30fps input)
		"-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "128k",
		"-f", "hls",
		"-hls_time", fmt.Sprintf("%d", cfg.SegmentSeconds),
		"-hls_list_size", fmt.Sprintf("%d", cfg.DVRWindow),
		"-hls_flags", "delete_segments+append_list+independent_segments+temp_file",
		"-hls_segment_filename", segmentPattern,
		"-y",
		playlist,
	)

	// Optional: also persist every segment forever (VOD) into a parallel
	// "recordings" folder using ffmpeg's `tee` muxer would be the next
	// step; kept out of this validation build to stay simple.
	_ = cfg.Record

	cmd := exec.Command("ffmpeg", args...)
	logPath := filepath.Join(outputDir, "ffmpeg.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return fmt.Errorf("creating log file: %w", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("starting ffmpeg: %w", err)
	}

	r.cmd = cmd
	r.logFile = logFile
	r.logPath = logPath
	r.playlist = playlist
	r.running = true
	r.lastErr = ""

	// Watch the process in the background so a crash updates our state
	// instead of us thinking it's still running.
	go func(c *exec.Cmd, path string) {
		_ = c.Wait()
		r.mu.Lock()
		if r.cmd == c {
			r.running = false
			r.lastErr = tailFile(path, 800)
		}
		r.mu.Unlock()
	}(cmd, logPath)

	return nil
}

// tailFile returns (roughly) the last n bytes of the file at path, used to
// surface ffmpeg's own error output without needing to open the log file
// separately.
func tailFile(path string, n int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	start := int64(0)
	if info.Size() > n {
		start = info.Size() - n
	}
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil {
		return ""
	}
	return string(buf)
}

func (r *Runner) Stop() error {
	r.mu.Lock()
	cmd := r.cmd
	logFile := r.logFile
	r.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
		return nil
	}

	// Ask ffmpeg to shut down cleanly (writes a valid final playlist) before
	// force-killing it.
	_ = cmd.Process.Signal(syscall.SIGINT)

	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
	}

	if logFile != nil {
		logFile.Close()
	}

	r.mu.Lock()
	r.running = false
	r.cmd = nil
	r.logFile = nil
	r.mu.Unlock()

	return nil
}

// inputArgs builds the ffmpeg input flags for grabbing a live camera on the
// current OS. This is the one place that needs to change if you add a new
// platform or switch to an IP camera / RTMP input instead of a local webcam.
func inputArgs(cam camera.Camera) []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"-f", "avfoundation", "-framerate", "30", "-i", cam.Device + ":none"}
	case "windows":
		return []string{"-f", "dshow", "-i", "video=" + cam.Device}
	default: // linux
		// Most UVC "HD Webcam" devices expose MJPEG as their high-res/high-fps
		// mode and only support raw YUYV at low resolutions or low framerates.
		// Without -input_format, ffmpeg/v4l2 often picks a raw mode that can't
		// actually deliver 30fps and exits immediately. Forcing mjpeg here
		// matches what most webcams actually support at 720p/1080p@30fps.
		//
		// -use_wallclock_as_timestamps 1: many UVC drivers hand back frame
		// timestamps that aren't perfectly monotonic/evenly spaced. Left
		// alone, those irregular PTS values propagate into the encoded
		// stream and make the browser's MSE SourceBuffer reject segments
		// (bufferAppendError) even though the video "looks fine" to ffmpeg.
		// Regenerating timestamps from the system clock fixes that at the
		// source.
		return []string{
			"-f", "v4l2",
			"-input_format", "mjpeg",
			"-framerate", "30",
			"-video_size", "1280x720",
			"-use_wallclock_as_timestamps", "1",
			"-i", cam.Device,
		}
	}
}
