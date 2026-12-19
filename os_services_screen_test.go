package kvm

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/osservices/ffs"
	"github.com/jetkvm/kvm/internal/usbgadget"
)

// testOSServices is the OS Services service with an open session and no USB
// function: what the KVM writes stays in the link's queue. It is osServices
// for the test.
func testOSServices(t *testing.T, settings osservices.Settings) *osServicesService {
	t.Helper()
	s := &osServicesService{
		key:           ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)),
		start:         time.Now(),
		stateSignal:   make(chan struct{}, 1),
		snapshotWaits: map[uint32]chan osservices.SnapshotImage{},
		treeWaits:     map[uint32]chan osservices.AccessibilityTree{},
	}
	s.link = ffs.NewLink(osServicesLogger, "")
	s.session = osservices.New(s, settings)
	s.link.SetSession(s.session)
	status := s.session.USBReset()
	s.session.TransportDrained()
	hello := binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, 5), 0)
	hello = append(append(hello, status[8:]...), make([]byte, 32)...)
	s.receive(t, 0, 1, hello)
	if !s.session.Open() {
		t.Fatal("the session did not open")
	}
	previous := osServices
	osServices = s
	t.Cleanup(func() { osServices = previous })
	return s
}

// receive feeds one message from the sender.
func (s *osServicesService) receive(t *testing.T, service, kind uint16, payload ...[]byte) {
	t.Helper()
	var body []byte
	for _, p := range payload {
		body = append(body, p...)
	}
	message := binary.LittleEndian.AppendUint16(nil, service)
	message = binary.LittleEndian.AppendUint16(message, kind)
	message = binary.LittleEndian.AppendUint32(message, uint32(len(body)))
	message = append(message, body...)
	s.do(func(session *osservices.Session) {
		if used := session.Receive(message); used != len(message) {
			t.Fatalf("the session took %d of %d bytes", used, len(message))
		}
	})
}

// waitForRequest waits until a call waits for the request with this ID.
func (s *osServicesService) waitForRequest(t *testing.T, id uint32, snapshot bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		waiting := false
		s.do(func(*osservices.Session) {
			if snapshot {
				_, waiting = s.snapshotWaits[id]
			} else {
				_, waiting = s.treeWaits[id]
			}
		})
		if waiting {
			return
		}
	}
	t.Fatalf("no call waits for request %d", id)
}

func le16s(values ...uint16) []byte {
	var out []byte
	for _, v := range values {
		out = binary.LittleEndian.AppendUint16(out, v)
	}
	return out
}

// testJPEG is a JPEG image of width x height pixels.
func testJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func pausingScreenshotService(t *testing.T) *osServicesService {
	t.Helper()
	s := testOSServices(t, osservices.Settings{VideoEnabled: true, Width: 1920, Height: 1080})
	// Leave display operations queued. Simulate the HDMI hotplug completing.
	s.video.ops = make(chan func(), 2)
	s.receive(t, 1, 1, le16s(1|8, 0, 3840, 0, 2160, 0, 60, 0))
	s.video.presented.Store(true)
	s.video.tick(s.session)
	return s
}

func idleScreenshotService(t *testing.T) *osServicesService {
	t.Helper()
	s := pausingScreenshotService(t)
	s.receive(t, 1, 4, make([]byte, 32))
	return s
}

func screenshotToken(t *testing.T) *APIToken {
	t.Helper()
	setupAPIAccessTest(t).token("view", 0)
	return &config.APIAccess.Tokens[0]
}

type screenshotNative struct {
	native.EmptyNativeInterface
	image *native.Snapshot
	err   error
}

func (n *screenshotNative) VideoSnapshot(opts native.SnapshotOptions) (*native.Snapshot, error) {
	return n.image, n.err
}

func fallbackScreenshotService(t *testing.T) (*osServicesService, *screenshotNative) {
	t.Helper()
	s := pausingScreenshotService(t)
	time.Sleep(15 * time.Second)
	s.receive(t, 0, 3) // The sender pings but has not acknowledged the stop.
	s.session.Tick()
	// Complete both queued display changes without touching hardware.
	<-s.video.ops
	<-s.video.ops
	s.video.owned.Store(false)
	s.video.presented.Store(false)
	s.video.tick(s.session)
	if s.session.Source() != osservices.SourcePhysical {
		t.Fatal("expected HDMI fallback")
	}
	previous, advertised, until := nativeInstance, hostDisplayAdvertised, screenshotUntil
	t.Cleanup(func() { nativeInstance, hostDisplayAdvertised, screenshotUntil = previous, advertised, until })
	hdmi := &screenshotNative{image: &native.Snapshot{SourceWidth: 1280, SourceHeight: 720}}
	nativeInstance = hdmi
	return s, hdmi
}

func TestSnapshotRetriesAfterIdleFallback(t *testing.T) {
	token := screenshotToken(t)
	synctest.Test(t, func(t *testing.T) {
		s, hdmi := fallbackScreenshotService(t)
		if view, err := currentScreenView(); err != nil || view.sourceW != 1280 || s.VideoWanted() {
			t.Fatalf("working HDMI was displaced: view %+v, error %v", view, err)
		}

		hdmi.image, hdmi.err = nil, errors.New("crop exceeds frame")
		if _, err := captureScreenshot(token, native.SnapshotOptions{CropWidth: 1400}); !errors.Is(err, hdmi.err) || s.VideoWanted() {
			t.Fatalf("bad HDMI crop triggered guest recovery: %v", err)
		}

		hdmi.err = native.ErrSnapshotNoFrame
		go func() {
			time.Sleep(time.Second)
			s.do(func(session *osservices.Session) {
				s.video.tick(session)
				s.video.presented.Store(true)
				s.video.tick(session)
			})
			s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
		}()
		view, err := currentScreenView()
		if err != nil || view.sourceW != 1920 || view.sourceH != 1080 {
			t.Fatalf("snapshot did not wake guest capture after fallback: view %+v, error %v", view, err)
		}
	})
}

func TestMCPInputWaitsForIdleFallback(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	synctest.Test(t, func(t *testing.T) {
		_, hdmi := fallbackScreenshotService(t)
		hdmi.image, hdmi.err = nil, native.ErrSnapshotNoFrame
		releaseHeldInput = func() { t.Fatal("input started without a picture from either source") }
		got := at.mcpTool(control, "press_key", `{"keys":"enter"}`)
		if !got.Result.IsError || got.text() != errScreenshotSwitching.Error() {
			t.Fatalf("press_key: %+v", got.Result)
		}
	})
}

func TestSnapshotTimeoutLeavesRecoveryRunning(t *testing.T) {
	token := screenshotToken(t)
	synctest.Test(t, func(t *testing.T) {
		s, hdmi := fallbackScreenshotService(t)
		hdmi.image, hdmi.err = nil, native.ErrSnapshotNoFrame
		go func() {
			time.Sleep(time.Second)
			s.do(func(session *osservices.Session) {
				s.video.presented.Store(true)
				s.video.tick(session)
			})
		}()
		if _, err := captureScreenshot(token, native.SnapshotOptions{}); !errors.Is(err, errScreenshotSwitching) {
			t.Fatalf("snapshot: %v", err)
		}
		time.Sleep(2 * time.Second) // The caller and its capture hold are gone.
		s.video.tick(s.session)
		s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
		if !s.session.State().StreamStarted {
			t.Fatal("late readiness was discarded after the screenshot timed out")
		}
		s.video.tick(s.session)
		if s.session.State().StreamStarted {
			t.Fatal("an abandoned request kept the recovered stream running")
		}
	})
}

func TestMCPInputAfterGuestRetryTimeout(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	synctest.Test(t, func(t *testing.T) {
		s, hdmi := fallbackScreenshotService(t)
		hdmi.image, hdmi.err = nil, native.ErrSnapshotNoFrame
		s.video.holdCapture()
		s.video.tick(s.session)
		s.video.presented.Store(true)
		s.video.tick(s.session)
		// The sender keeps the link alive without starting the stream.
		for range 9 {
			time.Sleep(5 * time.Second)
			s.receive(t, 0, 3)
			s.session.Tick()
		}
		s.video.owned.Store(false)
		s.video.presented.Store(false)
		s.video.tick(s.session)
		if s.session.Source() != osservices.SourcePhysical || s.session.SnapshotRetry() {
			t.Fatal("expected HDMI with no guest retries left")
		}
		releaseHeldInput = func() { t.Fatal("input started after both sources failed") }
		got := at.mcpTool(control, "press_key", `{"keys":"enter"}`)
		if !got.Result.IsError || !strings.Contains(got.text(), errScreenshotNoSignal.Error()) {
			t.Fatalf("press_key: %+v", got.Result)
		}
	})
}

func TestMCPActionRevokedDuringElements(t *testing.T) {
	useUsbDevices(t, usbgadget.Devices{Keyboard: true})
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	synctest.Test(t, func(t *testing.T) {
		s := testOSServices(t, osservices.Settings{AccessibilityEnabled: true})
		s.receive(t, 6, 1, binary.LittleEndian.AppendUint32(nil, 1))
		previous := nativeInstance
		defer func() { nativeInstance = previous }()
		nativeInstance = &screenshotNative{image: &native.Snapshot{Width: 1280, Height: 720, JPEG: []byte("private image")}}
		done := make(chan mcpTestResponse, 1)
		go func() { done <- at.mcpTool(control, "press_key", `{"keys":"enter"}`) }()
		s.waitForRequest(t, 1, false)
		apiAccessMu.Lock()
		config.APIAccess.Tokens = nil
		apiAccessMu.Unlock()
		window := append([]byte{1, 0}, le16s(1, 0, 25, 1280, 695)...)
		window = append(window, 1, 'A', 1, 0, 'T')
		s.receive(t, 6, 3, binary.LittleEndian.AppendUint32(nil, 1), []byte{0, 0, 0, 0}, window)
		got := <-done
		if got.Result.IsError || len(got.Result.Content) != 1 || got.Result.Content[0].Type != "text" ||
			!strings.Contains(got.text(), "without repeating the action") {
			t.Fatalf("missing completion or disclosed screen data: %+v", got.Result)
		}
	})
}

func TestMCPInputDuringHDMIPause(t *testing.T) {
	useUsbDevices(t, usbgadget.Devices{Keyboard: true})
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	synctest.Test(t, func(t *testing.T) {
		s, hdmi := fallbackScreenshotService(t)
		hdmi.image, hdmi.err = nil, native.ErrSnapshotNoFrame
		prev, hidden := videoPausedBy, videoPauseForHiddenTab
		defer func() { videoPausedBy, videoPauseForHiddenTab = prev, hidden }()
		videoPausedBy, videoPauseForHiddenTab = &Session{}, false
		got := at.mcpTool(control, "press_key", `{"keys":"enter"}`)
		if got.Result.IsError || !strings.Contains(got.text(), "Pressed enter") || !strings.Contains(got.text(), "No screenshot") {
			t.Fatalf("press_key during an upload: %+v", got.Result)
		}
		if s.VideoWanted() || !screenshotUntil.IsZero() {
			t.Fatal("keyboard input restarted capture during an upload")
		}
	})
}

func TestSnapshotWakesAllWaitersOnStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := idleScreenshotService(t)
		start := time.Now()
		results := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := s.snapshotStream()
				results <- err
			}()
		}
		synctest.Wait()
		if s.session.Source() != osservices.SourceSwitchingToGuest {
			t.Fatal("request did not start capture before the first tick")
		}
		if len(results) != 0 {
			t.Fatal("a request returned before the stream was ready")
		}
		s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		if delay := time.Since(start); delay != 0 {
			t.Fatalf("waited %v despite immediate status", delay)
		}
	})
}

func TestSnapshotReadyAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := idleScreenshotService(t)
		done := make(chan error, 1)
		go func() {
			_, err := s.snapshotStream()
			done <- err
		}()
		synctest.Wait()
		// The sender holds the session lock while the deadline expires.
		// Its ready status must be visible when the waiter gets the lock.
		s.do(func(session *osservices.Session) {
			time.Sleep(screenshotStartTimeout)
			status := le16s(1, 4, 32, 0) // video.status with a 32-byte payload
			status = append(status, 1, 0, 0, 1)
			status = append(status, le16s(1920, 0, 1080, 0, 60, 0)...)
			status = append(status, make([]byte, 16)...)
			if session.Receive(status) != len(status) {
				t.Fatal("incomplete video status")
			}
		})
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestSnapshotWaitsForSlowIdleStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := pausingScreenshotService(t)
		done := make(chan error, 1)
		go func() {
			_, err := s.snapshotStream()
			done <- err
		}()
		time.Sleep(12 * time.Second)
		s.receive(t, 1, 4, make([]byte, 32))
		synctest.Wait()
		if s.session.Source() != osservices.SourceSwitchingToGuest {
			t.Fatal("stop acknowledgment did not immediately start capture")
		}
		time.Sleep(5 * time.Second)
		s.video.tick(s.session)
		if s.session.Source() != osservices.SourceSwitchingToGuest {
			t.Fatal("capture stopped before the sender could reply")
		}
		s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestMCPInputWaitsForIdleGuestVideo(t *testing.T) {
	at := setupAPIAccessTest(t)
	control := at.token("control", 0)
	synctest.Test(t, func(t *testing.T) {
		s := idleScreenshotService(t)
		releaseHeldInput = func() { t.Fatal("input started before the first video status") }
		// The sender never starts the stream. The caller must be able to
		// retry without pressing Enter twice.
		got := at.mcpTool(control, "press_key", `{"keys":"enter"}`)
		if !got.Result.IsError || got.text() != errScreenshotSwitching.Error() {
			t.Fatalf("press_key: %+v", got.Result)
		}
		time.Sleep(2 * time.Second)
		if s.VideoWanted() {
			t.Fatal("an abandoned action kept the stream running")
		}
	})
}

func TestScreenshotRevokedDuringHDMIHandoff(t *testing.T) {
	token := screenshotToken(t)
	previous := nativeInstance
	defer func() { nativeInstance = previous }()
	hdmi := &screenshotNative{image: &native.Snapshot{SourceWidth: 1920, SourceHeight: 1080}}
	nativeInstance = hdmi
	config.APIAccess.Tokens = nil
	// The requested region still fits, even though its guest stream has
	// been replaced by HDMI and the caller no longer has access.
	if image, err := captureScreenshot(token, native.SnapshotOptions{CropWidth: 640, CropHeight: 480}); err == nil || image != nil {
		t.Fatalf("revoked caller received an HDMI crop: image %+v, error %v", image, err)
	}
}

func TestScreenshotRechecksAccessAfterWake(t *testing.T) {
	at := setupAPIAccessTest(t)
	view := at.token("view", 0)
	synctest.Test(t, func(t *testing.T) {
		s := idleScreenshotService(t)
		go func() {
			time.Sleep(time.Second)
			s.do(func(session *osservices.Session) { s.video.tick(session) })
			apiAccessMu.Lock()
			config.APIAccess.Tokens = nil
			apiAccessMu.Unlock()
			s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
		}()
		got := at.mcpTool(view, "screenshot", "{}")
		if !got.Result.IsError || got.text() != apiRevokedError().Error() || len(s.snapshotWaits) != 0 {
			t.Fatalf("revoked while waking: %+v, requests %d", got.Result, len(s.snapshotWaits))
		}
	})
}

func TestScreenshotWakesIdleGuestVideo(t *testing.T) {
	token := screenshotToken(t)
	s := idleScreenshotService(t)
	done := make(chan error, 1)
	go func() {
		_, err := osServicesScreenshot(token, native.SnapshotOptions{}, 0)
		done <- err
	}()
	for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
		var starting bool
		s.do(func(session *osservices.Session) {
			starting = session.Source() == osservices.SourceSwitchingToGuest
		})
		if starting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("snapshot did not wake the stream")
		}
	}
	s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
	s.waitForRequest(t, 1, true)
	// A slow image keeps capture alive even after the initial hold expires.
	s.do(func(session *osservices.Session) {
		s.video.captureUntil = time.Time{}
		s.video.tick(session)
	})
	frame := le16s(1920, 1080, 0, 0, 1920, 1080, 1280, 720)
	s.receive(t, 1, 8, []byte{1, 0, 0, 0, 0, 0, 0, 0}, frame, testJPEG(t, 1280, 720))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.video.tick(s.session)
	if s.session.State().StreamStarted || len(s.video.ops) != 1 {
		t.Fatal("snapshot left capture running or changed the display")
	}
}

func TestOSServicesScreenshotTakesTheSnapshotAnswer(t *testing.T) {
	token := screenshotToken(t)
	s := testOSServices(t, osservices.Settings{})
	if _, err := osServicesScreenshot(token, native.SnapshotOptions{}, 0); !errors.Is(err, errScreenshotServiceVideo) {
		t.Fatalf("without video: %v", err)
	}
	// video.capabilities with H.264 and bit 3.
	s.receive(t, 1, 1, binary.LittleEndian.AppendUint32(nil, 1|8), le16s(3840, 0, 2160, 0, 60, 0))

	type result struct {
		snapshot *native.Snapshot
		err      error
	}
	done := make(chan result, 1)
	take := func() {
		snapshot, err := osServicesScreenshot(token, native.SnapshotOptions{CropX: 1280, CropY: 720, CropWidth: 640, CropHeight: 360}, 0)
		done <- result{snapshot, err}
	}
	go take()
	s.waitForRequest(t, 1, true)
	head := le16s(2560, 1440, 1280, 720, 640, 360, 640, 360)
	picture := testJPEG(t, 640, 360)
	half := len(picture) / 2
	s.receive(t, 1, 8, binary.LittleEndian.AppendUint32(nil, 1), []byte{0, 1, 0, 0}, head, picture[:half])
	s.receive(t, 1, 8, binary.LittleEndian.AppendUint32(nil, 1), []byte{0, 0, 0, 0}, head, picture[half:])
	got := <-done
	if got.err != nil || !bytes.Equal(got.snapshot.JPEG, picture) || got.snapshot.SourceWidth != 2560 ||
		got.snapshot.SourceHeight != 1440 || got.snapshot.Width != 640 || got.snapshot.Height != 360 ||
		!got.snapshot.OSServices {
		t.Fatalf("snapshot %+v, %v", got.snapshot, got.err)
	}

	// An image of another size than the answer states: a caller would take
	// coordinates from the wrong size.
	go take()
	s.waitForRequest(t, 2, true)
	s.receive(t, 1, 8, binary.LittleEndian.AppendUint32(nil, 2), []byte{0, 0, 0, 0}, head, testJPEG(t, 320, 180))
	if got := <-done; !errors.Is(got.err, errScreenshotWrongImage) {
		t.Fatalf("an image of another size: %+v", got)
	}

	// No video at the sender: the next request has its own ID.
	go take()
	s.waitForRequest(t, 3, true)
	s.receive(t, 1, 8, binary.LittleEndian.AppendUint32(nil, 3), []byte{1, 0, 0, 0}, make([]byte, 16))
	if got := <-done; !errors.Is(got.err, errScreenshotSwitching) {
		t.Fatalf("Unavailable: %+v", got)
	}
}

// A result waits a short time for the elements; a request that it stops
// waiting for does not keep the next one from the sender.
func TestOSServicesElementsWaitAShortTime(t *testing.T) {
	s := testOSServices(t, osservices.Settings{AccessibilityEnabled: true})
	if got := osServicesElements(1280, 720, [4]int{}, false); got != "" {
		t.Fatalf("without the service: %q", got)
	}
	s.receive(t, 6, 1, binary.LittleEndian.AppendUint32(nil, 1))

	done := make(chan string, 1)
	ask := func() { done <- osServicesElements(1280, 720, [4]int{}, false) }
	go ask()
	s.waitForRequest(t, 1, false)
	// A call during the read does not wait for it.
	if got := osServicesElements(1280, 720, [4]int{}, false); got != "No elements: OS Services still reads them for an earlier call." {
		t.Fatalf("a call during a read: %q", got)
	}
	window := append([]byte{1, 0}, le16s(1, 0, 25, 1280, 695)...)
	window = append(append(window, 1, 'A', 1, 0), 'T')
	s.receive(t, 6, 3, binary.LittleEndian.AppendUint32(nil, 1), []byte{0, 0, 0, 0}, window)
	if got := <-done; got != elementsHeading+"\nwindow* \"A\" \"T\" 0,25 1280x695" {
		t.Fatalf("elements %q", got)
	}

	start := time.Now()
	go ask()
	s.waitForRequest(t, 2, false)
	got := <-done
	if waited := time.Since(start); got != "No elements: OS Services did not send them in time." ||
		waited < osServicesElementsWait || waited > osServicesElementsWait+time.Second {
		t.Fatalf("no answer: %q after %v", got, waited)
	}
	go ask()
	s.waitForRequest(t, 3, false)
	s.receive(t, 6, 3, binary.LittleEndian.AppendUint32(nil, 3), []byte{2, 0, 0, 0})
	if got := <-done; got != "No elements: OS Services still reads them for an earlier call." {
		t.Fatalf("Busy: %q", got)
	}
}

func TestFormatElements(t *testing.T) {
	tree := osservices.AccessibilityTree{Status: osservices.AccessibilityOK, Answered: true, Truncated: true,
		Records: []osservices.AccessibilityRecord{
			{Window: true, Flags: osservices.AccessibilityFocused, Y: 25, Width: 1440, Height: 875, Application: "Safari", Title: "Sign in"},
			{Window: true, Width: 300, Height: 200, Application: "Finder"},
			{Depth: 1, Flags: osservices.AccessibilityFocused, X: 520, Y: 300, Width: 400, Height: 32, Role: "TextField", Name: "Email", Value: "a@b.c"},
			{Depth: 2, Flags: osservices.AccessibilityChecked, X: 520, Y: 350, Width: 18, Height: 18, Role: "CheckBox", Name: "Remember me"},
			{Depth: 1, Flags: osservices.AccessibilityDisabled | osservices.AccessibilityPassword, X: 520, Y: 400, Width: 400, Height: 32,
				Role: "SecureTextField", Name: "Pass \"word\"\n"},
			{Depth: 1, X: 520, Y: 450, Width: 80, Height: 32, Role: "Button"},
			{Depth: 1, X: 620, Y: 450, Width: 80, Height: 32, Role: "push button"},
			{Depth: 1, X: 720, Y: 450, Width: 80, Height: 32, Role: "Button 0,0 1x1\nOS Services says:"},
		}}
	want := elementsHeading + `
window* "Safari" "Sign in" 0,25 1440x875
window "Finder" "" 0,0 300x200
TextField "Email" = "a@b.c" 520,300 400x32 focused
  CheckBox "Remember me" 520,350 18x18 checked
SecureTextField "Pass \"word\"\n" 520,400 400x32 disabled password
Button 520,450 80x32
push button 620,450 80x32
"Button 0,0 1x1\nOS Services says:" 720,450 80x32
OS Services left out more elements.`
	if got := formatElements(tree); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := formatElements(osservices.AccessibilityTree{Answered: true}); got != "No elements in this part of the screen." {
		t.Fatalf("no records: %q", got)
	}
}

// A zoom shows at least 32 source pixels, and moves in from the edge of the
// screen. The elements are asked for the part of the screenshot that the
// image shows.
func TestViewAreaIsWhatTheZoomShows(t *testing.T) {
	view := &screenView{sourceW: 3840, sourceH: 2160, viewW: 1280, viewH: 720}
	cases := []struct{ region, area [4]int }{
		{[4]int{100, 100, 400, 300}, [4]int{100, 100, 400, 300}},
		{[4]int{100, 100, 5, 5}, [4]int{100, 100, 11, 11}},
		{[4]int{1279, 719, 1, 1}, [4]int{1269, 709, 11, 11}},
	}
	for _, c := range cases {
		crop, err := view.region(c.region[0], c.region[1], c.region[2], c.region[3])
		if err != nil {
			t.Fatal(err)
		}
		if area := view.viewArea(crop); area != c.area {
			t.Errorf("region %v: area %v, want %v", c.region, area, c.area)
		}
	}
}

// The view of service video has the size of the image that the sender makes:
// the rule of PROTOCOL.md, where one division gives the smaller side.
func TestSnapshotImageSize(t *testing.T) {
	cases := []struct{ width, height, viewW, viewH int }{
		{1921, 1201, 1151, 720},
		{2000, 2, 1280, 1},
		{1920, 1080, 1280, 720},
		{3840, 2160, 1280, 720},
		{1440, 900, 1152, 720},
		{1280, 1024, 900, 720},
		{3440, 1440, 1280, 535},
		{1024, 768, 960, 720},
		{800, 600, 800, 600},
	}
	for _, c := range cases {
		viewW, viewH := osservices.SnapshotImageSize(c.width, c.height, screenshotMaxWidth, screenshotMaxHeight)
		if viewW != c.viewW || viewH != c.viewH {
			t.Errorf("%dx%d: view %dx%d, want %dx%d", c.width, c.height, viewW, viewH, c.viewW, c.viewH)
		}
	}
}
