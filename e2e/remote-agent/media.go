package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	vidiocQuerycap  = 0x80685600
	vidiocSFmt      = 0xc0d05605
	vidiocReqbufs   = 0xc0145608
	vidiocQuerybuf  = 0xc0585609
	vidiocQbuf      = 0xc058560f
	vidiocDqbuf     = 0xc0585611
	vidiocStreamon  = 0x40045612
	vidiocStreamoff = 0x40045613
	vidiocSParm     = 0xc0cc5616

	v4l2BufTypeVideoCapture = 1
	v4l2MemoryMmap          = 1
	v4l2CapVideoCapture     = 0x00000001
	v4l2PixFmtMJPEG         = 0x47504a4d
	cameraBuffers           = 4
)

type CameraCaptureRequest struct {
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	FPS      int     `json:"fps"`
	Seconds  float64 `json:"seconds"`
	Timeline bool    `json:"timeline"`
}

type RGB struct {
	R float64 `json:"r"`
	G float64 `json:"g"`
	B float64 `json:"b"`
}

type CameraCaptureResult struct {
	Device       string              `json:"device"`
	Frames       int                 `json:"frames"`
	FPS          float64             `json:"fps"`
	FirstFrameMs float64             `json:"first_frame_ms"`
	MaxGapMs     float64             `json:"max_gap_ms"`
	AvgBytes     int                 `json:"avg_bytes"`
	Invalid      int                 `json:"invalid"`
	WrongSize    int                 `json:"wrong_size"`
	Mean         RGB                 `json:"mean"`
	Timeline     []CameraFrameSample `json:"timeline,omitempty"`
}

type CameraFrameSample struct {
	TimeMs float64 `json:"time_ms"`
	Bytes  int     `json:"bytes"`
	Center RGB     `json:"center"`
}

type capturedFrame struct {
	at   time.Time
	jpeg []byte
}

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if e != 0 {
		return e
	}
	return nil
}

func findJetKVMCamera() (string, error) {
	nodes, _ := filepath.Glob("/sys/class/video4linux/video*")
	for _, node := range nodes {
		if !strings.Contains(readSysFile(filepath.Join(node, "name")), "JetKVM") {
			continue
		}
		dev := "/dev/" + filepath.Base(node)
		f, err := os.OpenFile(dev, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		var caps [104]byte
		err = ioctl(f.Fd(), vidiocQuerycap, unsafe.Pointer(&caps[0]))
		f.Close()
		if err == nil && binary.LittleEndian.Uint32(caps[88:])&v4l2CapVideoCapture != 0 {
			return dev, nil
		}
	}
	return "", errors.New("no JetKVM camera video node")
}

func captureCamera(req CameraCaptureRequest) (CameraCaptureResult, error) {
	dev, err := findJetKVMCamera()
	if err != nil {
		return CameraCaptureResult{}, err
	}
	res := CameraCaptureResult{Device: dev}
	f, err := os.OpenFile(dev, os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		return res, err
	}
	defer f.Close()
	fd := f.Fd()

	var format [208]byte
	binary.LittleEndian.PutUint32(format[0:], v4l2BufTypeVideoCapture)
	binary.LittleEndian.PutUint32(format[8:], uint32(req.Width))
	binary.LittleEndian.PutUint32(format[12:], uint32(req.Height))
	binary.LittleEndian.PutUint32(format[16:], v4l2PixFmtMJPEG)
	if err := ioctl(fd, vidiocSFmt, unsafe.Pointer(&format[0])); err != nil {
		return res, fmt.Errorf("VIDIOC_S_FMT: %w", err)
	}
	var parm [204]byte
	binary.LittleEndian.PutUint32(parm[0:], v4l2BufTypeVideoCapture)
	binary.LittleEndian.PutUint32(parm[12:], 1)
	binary.LittleEndian.PutUint32(parm[16:], uint32(req.FPS))
	if err := ioctl(fd, vidiocSParm, unsafe.Pointer(&parm[0])); err != nil {
		return res, fmt.Errorf("VIDIOC_S_PARM: %w", err)
	}

	var rb [20]byte
	binary.LittleEndian.PutUint32(rb[0:], cameraBuffers)
	binary.LittleEndian.PutUint32(rb[4:], v4l2BufTypeVideoCapture)
	binary.LittleEndian.PutUint32(rb[8:], v4l2MemoryMmap)
	if err := ioctl(fd, vidiocReqbufs, unsafe.Pointer(&rb[0])); err != nil {
		return res, fmt.Errorf("VIDIOC_REQBUFS: %w", err)
	}
	count := int(binary.LittleEndian.Uint32(rb[0:]))
	maps := make([][]byte, count)
	defer func() {
		for _, m := range maps {
			if m != nil {
				syscall.Munmap(m)
			}
		}
	}()
	newBuf := func(index int) []byte {
		b := make([]byte, 88)
		binary.LittleEndian.PutUint32(b[0:], uint32(index))
		binary.LittleEndian.PutUint32(b[4:], v4l2BufTypeVideoCapture)
		binary.LittleEndian.PutUint32(b[60:], v4l2MemoryMmap)
		return b
	}
	for i := range count {
		b := newBuf(i)
		if err := ioctl(fd, vidiocQuerybuf, unsafe.Pointer(&b[0])); err != nil {
			return res, fmt.Errorf("VIDIOC_QUERYBUF: %w", err)
		}
		offset := binary.LittleEndian.Uint32(b[64:])
		length := binary.LittleEndian.Uint32(b[72:])
		m, err := syscall.Mmap(int(fd), int64(offset), int(length), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
		if err != nil {
			return res, fmt.Errorf("mmap: %w", err)
		}
		maps[i] = m
		if err := ioctl(fd, vidiocQbuf, unsafe.Pointer(&b[0])); err != nil {
			return res, fmt.Errorf("VIDIOC_QBUF: %w", err)
		}
	}

	bufType := uint32(v4l2BufTypeVideoCapture)
	if err := ioctl(fd, vidiocStreamon, unsafe.Pointer(&bufType)); err != nil {
		return res, fmt.Errorf("VIDIOC_STREAMON: %w", err)
	}
	defer ioctl(fd, vidiocStreamoff, unsafe.Pointer(&bufType))

	start := time.Now()
	deadline := start.Add(time.Duration(req.Seconds * float64(time.Second)))
	var first, last time.Time
	var totalBytes int
	var lastGood []byte
	var kept []capturedFrame
	for time.Now().Before(deadline) {
		b := newBuf(0)
		err := ioctl(fd, vidiocDqbuf, unsafe.Pointer(&b[0]))
		if errors.Is(err, syscall.EAGAIN) {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		if err != nil {
			return res, fmt.Errorf("VIDIOC_DQBUF: %w", err)
		}
		now := time.Now()
		index := binary.LittleEndian.Uint32(b[0:])
		used := binary.LittleEndian.Uint32(b[8:])
		frame := bytes.Clone(maps[index][:used])
		if err := ioctl(fd, vidiocQbuf, unsafe.Pointer(&b[0])); err != nil {
			return res, fmt.Errorf("VIDIOC_QBUF: %w", err)
		}
		if first.IsZero() {
			first = now
			res.FirstFrameMs = float64(now.Sub(start).Microseconds()) / 1000
		} else if gap := float64(now.Sub(last).Microseconds()) / 1000; gap > res.MaxGapMs {
			res.MaxGapMs = gap
		}
		last = now
		res.Frames++
		totalBytes += len(frame)
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(frame))
		switch {
		case err != nil:
			res.Invalid++
		case cfg.Width != req.Width || cfg.Height != req.Height:
			res.WrongSize++
		default:
			lastGood = frame
			if req.Timeline {
				kept = append(kept, capturedFrame{at: now, jpeg: frame})
			}
		}
	}
	for _, k := range kept {
		img, err := jpeg.Decode(bytes.NewReader(k.jpeg))
		if err != nil {
			res.Invalid++
			continue
		}
		res.Timeline = append(res.Timeline, CameraFrameSample{
			TimeMs: float64(k.at.UnixMicro()) / 1000,
			Bytes:  len(k.jpeg),
			Center: centerColor(img),
		})
	}
	if res.Frames > 0 {
		res.AvgBytes = totalBytes / res.Frames
	}
	if res.Frames > 1 {
		res.FPS = float64(res.Frames-1) / last.Sub(first).Seconds()
	}
	if lastGood != nil {
		img, err := jpeg.Decode(bytes.NewReader(lastGood))
		if err != nil {
			res.Invalid++
		} else {
			res.Mean = meanColor(img)
		}
	}
	return res, nil
}

func meanColor(img image.Image) RGB {
	b := img.Bounds()
	var r, g, bl, n float64
	for y := b.Min.Y; y < b.Max.Y; y += 8 {
		for x := b.Min.X; x < b.Max.X; x += 8 {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			r += float64(cr >> 8)
			g += float64(cg >> 8)
			bl += float64(cb >> 8)
			n++
		}
	}
	return RGB{R: r / n, G: g / n, B: bl / n}
}

func centerColor(img image.Image) RGB {
	b := img.Bounds()
	inner := image.Rect(
		b.Min.X+b.Dx()*3/8, b.Min.Y+b.Dy()*3/8,
		b.Min.X+b.Dx()*5/8, b.Min.Y+b.Dy()*5/8,
	)
	if sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return meanColor(sub.SubImage(inner))
	}
	return meanColor(img)
}

type MicrophoneRecordRequest struct {
	Seconds float64 `json:"seconds"`
	ToneHz  float64 `json:"tone_hz"`
}

type MicrophoneRecordResult struct {
	PCM         string  `json:"pcm"`
	Rate        int     `json:"rate"`
	Samples     int     `json:"samples"`
	RMSDB       float64 `json:"rms_db"`
	Peak        int     `json:"peak"`
	ToneRatio   float64 `json:"tone_ratio"`
	SilentGaps  int     `json:"silent_gaps"`
	ToneStartMs float64 `json:"tone_start_ms"`
}

var arecordDeviceRE = regexp.MustCompile(`^card ([0-9]+): ([^ ]+) \[(.*)\], device ([0-9]+):`)

func findJetKVMMicrophone() (string, error) {
	out, err := exec.Command("arecord", "-l").Output()
	if err != nil {
		return "", fmt.Errorf("arecord -l: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		m := arecordDeviceRE.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		card, _ := strconv.Atoi(m[1])
		usbID := readSysFile(filepath.Join("/proc/asound", "card"+strconv.Itoa(card), "usbid"))
		if strings.EqualFold(strings.TrimSpace(usbID), "1d6b:0104") {
			return fmt.Sprintf("hw:%d,%s", card, m[4]), nil
		}
	}
	return "", errors.New("no JetKVM capture device")
}

const micRate = 16000

func recordMicrophone(req MicrophoneRecordRequest) (MicrophoneRecordResult, error) {
	pcm, err := findJetKVMMicrophone()
	if err != nil {
		return MicrophoneRecordResult{}, err
	}
	res := MicrophoneRecordResult{PCM: pcm, Rate: micRate}
	frames := int(req.Seconds * micRate)
	cmd := exec.Command("arecord", "-q", "-D", pcm, "-f", "S16_LE", "-r", strconv.Itoa(micRate), "-c", "1", "-t", "raw", "-s", strconv.Itoa(frames))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return res, fmt.Errorf("arecord: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	samples := make([]float64, len(out)/2)
	for i := range samples {
		v := int16(binary.LittleEndian.Uint16(out[2*i:]))
		samples[i] = float64(v)
		if a := int(math.Abs(float64(v))); a > res.Peak {
			res.Peak = a
		}
	}
	res.Samples = len(samples)
	analyzeTone(samples, req.ToneHz, &res)
	return res, nil
}

func analyzeTone(samples []float64, toneHz float64, res *MicrophoneRecordResult) {
	if len(samples) == 0 {
		return
	}
	var energy float64
	for _, s := range samples {
		energy += s * s
	}
	res.RMSDB = 20 * math.Log10(math.Sqrt(energy/float64(len(samples)))/32768+1e-12)

	const window = micRate / 100
	start := -1
	end := -1
	for i := 0; i+window <= len(samples); i += window {
		if windowRMS(samples[i:i+window]) > 0.01*32768 {
			if start < 0 {
				start = i
			}
			end = i + window
		}
	}
	if start < 0 || toneHz <= 0 {
		return
	}
	res.ToneStartMs = float64(start) * 1000 / micRate
	for i := start; i+window <= end; i += window {
		if windowRMS(samples[i:i+window]) < 0.003*32768 {
			res.SilentGaps++
		}
	}
	const block = micRate / 10
	var tonePower, total float64
	for i := start; i+block <= end; i += block {
		b := samples[i : i+block]
		tonePower += goertzelPower(b, toneHz)
		for _, s := range b {
			total += s * s
		}
	}
	res.ToneRatio = tonePower / (total + 1e-12)
}

func windowRMS(samples []float64) float64 {
	var e float64
	for _, s := range samples {
		e += s * s
	}
	return math.Sqrt(e / float64(len(samples)))
}

func goertzelPower(samples []float64, freq float64) float64 {
	k := 2 * math.Cos(2*math.Pi*freq/micRate)
	var s1, s2 float64
	for _, x := range samples {
		s0 := x + k*s1 - s2
		s2, s1 = s1, s0
	}
	return (s1*s1 + s2*s2 - k*s1*s2) * 2 / float64(len(samples))
}

type MicrophoneMixerRequest struct {
	Muted    bool    `json:"muted"`
	VolumeDB float64 `json:"volume_db"`
}

func setMicrophoneMixer(req MicrophoneMixerRequest) error {
	pcm, err := findJetKVMMicrophone()
	if err != nil {
		return err
	}
	card := strings.TrimPrefix(strings.SplitN(pcm, ",", 2)[0], "hw:")
	state := "on"
	if req.Muted {
		state = "off"
	}
	raw := int(math.Round((math.Max(-100, math.Min(0, req.VolumeDB)) + 100) * 256))
	for _, args := range [][]string{
		{"-c", card, "cset", "name=Capture Volume Capture Switch", state},
		{"-c", card, "cset", "name=Capture Volume Capture Volume", strconv.Itoa(raw)},
	} {
		if out, err := exec.Command("amixer", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("amixer %v: %w: %s", args, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}
