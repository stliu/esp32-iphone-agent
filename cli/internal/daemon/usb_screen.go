package daemon

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

func devicectlScreenshot(ctx context.Context, device string) (image.Image, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("USB screenshots require macOS and Xcode")
	}
	dir, err := os.MkdirTemp("", "esp32agent-screen-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "screen.png")
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/xcrun", "devicectl", "device", "capture", "screenshot",
		"--timeout", "8", "--device", device, "--destination", path).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("devicectl screenshot: %w: %s", err, out)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func (s *Server) usbScreenshot(ctx context.Context, boardID string) (image.Image, error) {
	capture := s.captureUSB
	if capture == nil {
		capture = devicectlScreenshot
	}
	img, err := capture(ctx, s.USBScreens[boardID])
	if err != nil {
		return nil, err
	}
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("USB screenshot is empty")
	}
	// CoreDevice can return a successful but all-black capture when the display is asleep.
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, blue, _ := img.At(x, y).RGBA()
			if r|g|blue != 0 {
				return img, nil
			}
		}
	}
	return nil, errors.New("USB screenshot is black; wake the iPhone and try again")
}

// pointerScreen routes pointer feedback through the same screen source as the active screenshot.
type pointerScreen struct {
	*Conn
	server *Server
}

// usbFreshLeast covers one devicectl capture (~0.8-1.2s) plus scheduling.
const usbFreshLeast = 3 * time.Second

func (p pointerScreen) usbFrame() image.Image {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.usbShot
}

func (p pointerScreen) pinned() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.usbOnly
}

func (p pointerScreen) Live() bool {
	if p.pinned() {
		return p.usbFrame() != nil
	}
	return p.usbFrame() != nil || p.Conn.Live()
}

func (p pointerScreen) Frame() image.Image {
	if p.pinned() {
		return p.usbFrame()
	}
	if img := p.usbFrame(); img != nil {
		return img
	}
	return p.Conn.Frame()
}

func (p pointerScreen) SlowFrame() bool { return p.pinned() || p.usbFrame() != nil }

func (p pointerScreen) Settled(ctx context.Context, quiet, least, most time.Duration) {
	if !p.pinned() && p.usbFrame() == nil {
		p.Conn.Settled(ctx, quiet, least, most)
		return
	}
	// The USB capture that just finished already took longer than this settle.
	// Sleeping and shooting again left the disc still so AssistiveTouch hid it.
	_ = sleepCtx(ctx, least)
}

func (p pointerScreen) Fresh(ctx context.Context, since time.Time, timeout time.Duration) image.Image {
	pinned := p.pinned()
	prev := p.usbFrame()
	if !pinned && prev == nil {
		return p.Conn.Fresh(ctx, since, timeout)
	}
	if timeout < usbFreshLeast {
		timeout = usbFreshLeast
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if sleepCtx(ctx, max(time.Until(since), 0)) != nil {
		return nil
	}
	img, err := p.server.usbScreenshot(ctx, p.ID)
	if err != nil || img == nil {
		return nil
	}
	if prev != nil && img.Bounds().Size() != prev.Bounds().Size() {
		return nil
	}
	p.mu.Lock()
	p.usbShot = img
	p.mu.Unlock()
	return img
}
