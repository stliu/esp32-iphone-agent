package daemon

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/onehumanbeing/esp32-iphone-agent/cli/internal/pointer"
)

func TestScreenshotFallsBackAndPreservesCoordinates(t *testing.T) {
	c := newConn("test-board", "Test board", "ffmpeg")
	c.statusAt = time.Now()
	c.status["ap"], c.status["fz"] = "streaming", float64(1)
	c.frame = image.NewRGBA(image.Rect(0, 0, 48, 104))

	usb := image.NewRGBA(image.Rect(0, 0, 117, 253))
	usb.Set(30, 50, color.White)
	captures := 0
	s := &Server{
		Dir:        t.TempDir(),
		USBScreens: map[string]string{c.ID: "iphone"},
		captureUSB: func(_ context.Context, udid string) (image.Image, error) {
			if udid != "iphone" {
				t.Fatalf("device = %q", udid)
			}
			captures++
			return usb, nil
		},
	}
	ctx := context.Background()
	req := Request{Cmd: "screenshot", MaxSize: 200}
	assertShot := func(r Response, source string, w, h int) {
		t.Helper()
		d, _ := r.Data.(map[string]any)
		if r.Status != "ok" || d["source"] != source || d["width"] != w || d["height"] != h {
			t.Fatalf("screenshot: status=%q error=%q source=%v size=%vx%v",
				r.Status, r.Error, d["source"], d["width"], d["height"])
		}
	}
	assertShot(s.screenshot(ctx, c, req), "usb", 92, 200)

	// AirPlay recovers, but pending gestures still refer to the USB image.
	c.status["fz"] = float64(0)
	c.captured = time.Now()
	if w, h, err := c.size(); w != 92 || h != 200 || err != nil {
		t.Fatalf("coordinates changed after AirPlay recovered: %vx%v (%v)", w, h, err)
	}
	screen := pointerScreen{Conn: c, server: s}
	if !screen.SlowFrame() {
		t.Fatal("USB fallback screenshot was not treated as a slow frame source")
	}
	if screen.Frame() != usb || screen.Fresh(ctx, time.Now(), time.Second) != usb {
		t.Fatal("pointer feedback lost the USB source")
	}
	assertShot(s.screenshot(ctx, c, req), "airplay", 48, 104)
	if screen.SlowFrame() {
		t.Fatal("returned to AirPlay but SlowFrame stayed true")
	}
	if screen.Frame() != c.frame || captures != 2 {
		t.Fatalf("did not return to AirPlay: USB captures=%d", captures)
	}

	c.captured = time.Now().Add(-time.Minute)
	assertShot(s.screenshot(ctx, c, req), "usb", 92, 200)
}

func TestScreenshotUSBPreserveCoordSpace(t *testing.T) {
	c := newConn("test-board", "Test board", "ffmpeg")
	c.statusAt = time.Now()
	c.status["ap"], c.status["fz"] = "streaming", float64(0)
	c.shotSize = image.Pt(360, 780)

	usb := image.NewRGBA(image.Rect(0, 0, 117, 253))
	usb.Set(30, 50, color.White)
	s := &Server{
		Dir:        t.TempDir(),
		USBScreens: map[string]string{c.ID: "iphone"},
		captureUSB: func(context.Context, string) (image.Image, error) { return usb, nil },
	}
	r := s.screenshot(context.Background(), c, Request{Cmd: "screenshot", USB: true, PreserveCoordSpace: true})
	d, _ := r.Data.(map[string]any)
	if r.Status != "ok" || d["source"] != "usb" || d["width"] != 117 || d["height"] != 253 ||
		d["coord_space_preserved"] != true || d["coord_width"] != 360 || d["coord_height"] != 780 {
		t.Fatalf("unexpected response: %+v", r)
	}
	if w, h, err := c.size(); err != nil || w != 360 || h != 780 {
		t.Fatalf("shotSize overwritten: %.0fx%.0f (%v)", w, h, err)
	}
}

func TestUSBRejectsBlackAndReportsCaptureFailure(t *testing.T) {
	c := newConn("test-board", "Test board", "")
	c.statusAt = time.Now()
	c.status["ap"] = "idle"
	s := &Server{
		USBScreens: map[string]string{c.ID: "iphone"},
		captureUSB: func(context.Context, string) (image.Image, error) {
			return image.NewRGBA(image.Rect(0, 0, 10, 10)), nil
		},
	}
	ctx := context.Background()
	r := s.screenshot(ctx, c, Request{})
	if r.Status != "error" || !strings.Contains(r.Error, "mirroring is off") || !strings.Contains(r.Error, "screenshot is black") {
		t.Fatalf("black USB screenshot: %+v", r)
	}
	s.captureUSB = func(context.Context, string) (image.Image, error) {
		return nil, errors.New("phone disconnected")
	}
	r = s.screenshot(ctx, c, Request{USB: true})
	if r.Status != "error" || !strings.Contains(r.Error, "phone disconnected") {
		t.Fatalf("USB capture error: %+v", r)
	}
}

func TestPinnedUSBScreenNeverReadsAirPlay(t *testing.T) {
	c := newConn("test-board", "Test board", "ffmpeg")
	c.statusAt = time.Now()
	c.status["ap"], c.status["fz"], c.status["usb"] = "streaming", float64(1), "ok"
	poison := image.NewRGBA(image.Rect(0, 0, 8, 8))
	poison.Set(0, 0, color.RGBA{255, 0, 0, 255})
	c.frame = poison
	n := 0
	s := &Server{
		USBScreens: map[string]string{c.ID: "iphone"},
		captureUSB: func(context.Context, string) (image.Image, error) {
			n++
			img := image.NewRGBA(image.Rect(0, 0, 20, 40))
			img.Set(min(n, 19), 1, color.White)
			return img, nil
		},
	}
	if err := s.pinCalibrationScreen(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if !c.usbOnly || c.frame != poison {
		t.Fatal("pin changed the AirPlay frame or did not stick")
	}
	screen := pointerScreen{Conn: c, server: s}
	ctx := context.Background()
	first := screen.Frame()
	next := screen.Fresh(ctx, time.Now(), time.Second)
	screen.Settled(ctx, 10*time.Millisecond, 10*time.Millisecond, 20*time.Millisecond)
	last := screen.Frame()
	for _, img := range []image.Image{first, next, last} {
		if img == nil || img == poison || img.Bounds().Dx() != 20 {
			t.Fatalf("sample %v", img)
		}
	}
	if n != 2 { // pin and Fresh; Settled must not shoot again
		t.Fatalf("USB captures = %d", n)
	}
	if last != next {
		t.Fatal("Settled replaced the USB frame")
	}
	if !screen.SlowFrame() {
		t.Fatal("pinned USB was not a slow frame source")
	}
	if screen.Frame() == poison {
		t.Fatal("Frame fell back to AirPlay")
	}
}

func TestFrozenAirPlayDoesNotUseADownUSB(t *testing.T) {
	c := newConn("test-board", "Test board", "ffmpeg")
	c.statusAt = time.Now()
	c.status["ap"], c.status["fz"], c.status["usb"] = "streaming", float64(1), "off"
	s := &Server{
		USBScreens: map[string]string{c.ID: "iphone"},
		captureUSB: func(context.Context, string) (image.Image, error) {
			t.Fatal("captured while usb=off")
			return nil, nil
		},
	}
	err := s.pinCalibrationScreen(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err %v", err)
	}
}

func usbPointerFrame(mx, my int) image.Image {
	return pointerTestFrame((0.01+float64(mx)/410)*498, (0.005+float64(my)/870)*1080)
}

func TestCalibrateOnFrozenAirPlayUsesUSB(t *testing.T) {
	b := fakeBoard()
	var mu sync.Mutex
	x, y := 0, 0
	b.Handle = func(cmd string) string {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case cmd == "home":
			x, y = 0, 0
		case strings.HasPrefix(cmd, "move "):
			var dx, dy int
			fmt.Sscanf(cmd, "move %d %d", &dx, &dy)
			x, y = max(0, x+dx), max(0, y+dy)
		}
		return "ok"
	}
	client, s := start(t, fakeTransport{b})
	call(t, client, Request{Cmd: "pair"})
	b.Status(`{"ap":"streaming","fz":1,"usb":"ok","hid":"ok","vage":120,"fps":5.2}`)
	time.Sleep(50 * time.Millisecond)
	poison := image.NewRGBA(image.Rect(0, 0, 8, 8))
	poison.Set(0, 0, color.RGBA{1, 2, 3, 255})
	conn, err := s.conn(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	conn.frame = poison
	ptr := s.pointer(conn)
	ptr.Sleep = func(_ context.Context, _ time.Duration) error { return nil }
	captures := 0
	s.USBScreens = map[string]string{conn.ID: "iphone"}
	s.captureUSB = func(context.Context, string) (image.Image, error) {
		mu.Lock()
		mx, my := x, y
		mu.Unlock()
		captures++
		return usbPointerFrame(mx, my), nil
	}
	r, data := call(t, client, Request{Cmd: "calibrate"})
	if r.Status != "ok" {
		t.Fatalf("calibrate: %s (captures=%d)", r.Error, captures)
	}
	span, _ := data["span"].(map[string]any)
	w, _ := span["w"].(float64)
	h, _ := span["h"].(float64)
	if math.Abs(w-410) > 12 || math.Abs(h-870) > 25 {
		t.Fatalf("span %v x %v", w, h)
	}
	e, ok := data["error"].(float64)
	if !ok || e > pointer.RejectAbove {
		t.Fatalf("check miss %v", data["error"])
	}
	if captures < 5 {
		t.Fatalf("USB captures = %d", captures)
	}
	if conn.frame != poison {
		t.Fatal("calibration replaced the AirPlay frame")
	}
	if !strings.Contains(strings.Join(b.Commands, "\n"), "move 12 0") {
		t.Fatalf("commands %s", strings.Join(b.Commands, ","))
	}
	if strings.Contains(r.Error, "frozen") {
		t.Fatal(r.Error)
	}
}
