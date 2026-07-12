package camera

// Camera represents a video input source (webcam, capture card, IP cam, etc).
// The domain layer only knows "a camera has an ID, a name and a device
// reference" — it does NOT know how to talk to ffmpeg or the OS. That lives
// in infrastructure.
type Camera struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Device   string `json:"device"`   // OS-specific device path/index (e.g. /dev/video0, "0", "Integrated Camera")
	Platform string `json:"platform"` // linux | darwin | windows
}

// Source describes where a camera lives, so infrastructure can build the
// right ffmpeg input args without the domain caring about ffmpeg at all.
type Source struct {
	Camera Camera
}
