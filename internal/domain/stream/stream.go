package stream

import "time"

// Status represents the lifecycle state of a VideoStream.
type Status string

const (
	StatusStopped Status = "stopped"
	StatusRunning Status = "running"
	StatusError   Status = "error"
)

// Config holds the tunable, non-domain-specific parameters described in the
// architecture spec: segment duration and DVR window size.
type Config struct {
	SegmentSeconds int  `json:"segment_seconds"` // duration of each .ts segment (2-6s recommended)
	DVRWindow      int  `json:"dvr_window"`      // how many segments to keep (circular buffer size)
	Record         bool `json:"record"`          // whether to also persist the full stream as VOD
}

// DefaultConfig mirrors the example in the spec: 4s segments, enough
// segments to cover a reasonable DVR window.
func DefaultConfig() Config {
	return Config{
		SegmentSeconds: 4,
		DVRWindow:      450, // ~30 minutes at 4s/segment
		Record:         false,
	}
}

// VideoStream is the aggregate root of the domain. Note it never references
// a "Frame" — per the spec, frames are transient and only exist during
// capture/encode. The stream only ever deals in segments (via the
// SegmentBuffer/Playlist, not modeled here for brevity in this validation
// build — ffmpeg's own HLS muxer plays that role today, see infra/ffmpeg).
type VideoStream struct {
	ID        string    `json:"id"`
	CameraID  string    `json:"camera_id"`
	Status    Status    `json:"status"`
	Config    Config    `json:"config"`
	StartedAt time.Time `json:"started_at,omitempty"`
	Error     string    `json:"error,omitempty"`
}
