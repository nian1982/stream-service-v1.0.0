package camera

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	domain "streamserver/internal/domain/camera"
)

// Repository resolves the list of available cameras. Discovery of real
// hardware varies wildly per OS/driver, so this build uses a simple,
// explicit strategy: read a cameras.json config file if present (the easy,
// reliable way to add/rename/switch cameras), and fall back to a best-effort
// scan for common device paths (currently /dev/video* on Linux) so the
// laptop's built-in webcam is usually found with zero configuration.
type Repository struct {
	configPath string
}

func NewRepository(configPath string) *Repository {
	return &Repository{configPath: configPath}
}

func (r *Repository) List() ([]domain.Camera, error) {
	if cams, err := r.loadConfig(); err == nil && len(cams) > 0 {
		return cams, nil
	}
	return r.autoDetect(), nil
}

func (r *Repository) Get(id string) (domain.Camera, error) {
	cams, err := r.List()
	if err != nil {
		return domain.Camera{}, err
	}
	for _, c := range cams {
		if c.ID == id {
			return c, nil
		}
	}
	return domain.Camera{}, fmt.Errorf("camera %q not found", id)
}

func (r *Repository) loadConfig() ([]domain.Camera, error) {
	b, err := os.ReadFile(r.configPath)
	if err != nil {
		return nil, err
	}
	var cams []domain.Camera
	if err := json.Unmarshal(b, &cams); err != nil {
		return nil, err
	}
	return cams, nil
}

// autoDetect gives a sane default so "usar la cámara de la laptop" works out
// of the box without editing any config.
func (r *Repository) autoDetect() []domain.Camera {
	switch runtime.GOOS {
	case "linux":
		if cams := r.detectLinuxViaV4L2ctl(); len(cams) > 0 {
			return cams
		}
		return r.detectLinuxFallback()
	case "darwin":
		return []domain.Camera{
			{ID: "cam0", Name: "Cámara laptop (índice 0)", Device: "0", Platform: "darwin"},
			{ID: "cam1", Name: "Cámara externa (índice 1)", Device: "1", Platform: "darwin"},
		}
	case "windows":
		return []domain.Camera{
			{ID: "cam0", Name: "Cámara laptop (Integrated Camera)", Device: "Integrated Camera", Platform: "windows"},
		}
	default:
		return nil
	}
}

// detectLinuxViaV4L2ctl uses `v4l2-ctl --list-devices` to group /dev/videoN
// nodes by physical device. Modern UVC webcams commonly expose two nodes per
// camera (one real "Video Capture" node and one "Metadata Capture" node used
// internally for frame timestamps). v4l2-ctl lists them grouped under the
// same device name, in capture-node-first order, so we take only the first
// /dev/videoN per group — this is what avoids offering the metadata node as
// if it were a second camera.
func (r *Repository) detectLinuxViaV4L2ctl() []domain.Camera {
	out, err := exec.Command("v4l2-ctl", "--list-devices").Output()
	if err != nil {
		return nil
	}

	var cams []domain.Camera
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	var currentName string
	seenNameForGroup := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			// New device group header, e.g. "HD Webcam: HD Webcam (usb-...):"
			currentName = strings.TrimSuffix(strings.TrimSpace(line), ":")
			seenNameForGroup = false
			continue
		}
		path := strings.TrimSpace(line)
		if !strings.HasPrefix(path, "/dev/video") {
			continue // skip /dev/mediaN and similar, only real video nodes
		}
		if seenNameForGroup {
			continue // already took the first (capture) node for this device
		}
		seenNameForGroup = true
		cams = append(cams, domain.Camera{
			ID:       fmt.Sprintf("cam%d", len(cams)),
			Name:     fmt.Sprintf("%s (%s)", currentName, path),
			Device:   path,
			Platform: "linux",
		})
	}
	return cams
}

// detectLinuxFallback is used when v4l2-ctl isn't installed. It globs every
// /dev/video* node and probes each one with a fast, harmless ffmpeg call to
// confirm it actually supports "Video Capture" (metadata-only nodes fail
// this probe immediately), so we still avoid listing fake "cameras".
func (r *Repository) detectLinuxFallback() []domain.Camera {
	matches, _ := filepath.Glob("/dev/video*")
	sort.Strings(matches)

	var cams []domain.Camera
	for _, dev := range matches {
		if !canCapture(dev) {
			continue
		}
		cams = append(cams, domain.Camera{
			ID:       fmt.Sprintf("cam%d", len(cams)),
			Name:     fmt.Sprintf("Cámara %d (%s)", len(cams), dev),
			Device:   dev,
			Platform: "linux",
		})
	}
	if len(cams) == 0 {
		// Nothing detected (no ffmpeg/v4l2-ctl available, e.g. this sandbox,
		// or genuinely no camera) — still return a sane placeholder so the
		// API/UI has something to show; edit cameras.json if this is wrong.
		cams = append(cams, domain.Camera{
			ID: "cam0", Name: "Cámara laptop (por defecto /dev/video0)",
			Device: "/dev/video0", Platform: "linux",
		})
	}
	return cams
}

// canCapture asks ffmpeg to list the device's supported formats; metadata
// nodes and non-capture nodes return a non-zero exit / no formats and are
// filtered out.
func canCapture(dev string) bool {
	out, err := exec.Command("ffmpeg", "-hide_banner", "-f", "v4l2", "-list_formats", "all", "-i", dev).CombinedOutput()
	if err != nil && len(out) == 0 {
		return false
	}
	text := string(out)
	return strings.Contains(text, "Raw") || strings.Contains(text, "Compressed")
}
