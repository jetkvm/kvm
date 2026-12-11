package usbgadget

import (
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

func (u *UsbGadget) refreshCameraFunction() (bool, error) {
	if _, err := os.Lstat(path.Join(u.configC1Path, cameraFunctionDir)); err != nil {
		return false, nil
	}
	links, err := readOrderedSymlinks(u.configC1Path)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(links, func(l symlink) bool { return path.Base(l.Path) == cameraFunctionDir })
	if i < 0 {
		return false, nil
	}
	tail := links[i:]
	for j := len(tail) - 1; j >= 0; j-- {
		if err := os.Remove(tail[j].Path); err != nil {
			return false, fmt.Errorf("unlink %s: %w", tail[j].Path, err)
		}
	}
	for _, l := range tail {
		if err := os.Symlink(l.Target, l.Path); err != nil {
			return false, fmt.Errorf("link %s: %w", l.Path, err)
		}
	}
	u.log.Info().Int("functions", len(tail)).Msg("linked the USB camera function again before the bind")
	return true, nil
}

const (
	CameraFunctionName = "JetKVM Camera"
	CameraMaxPacket    = 1024
	cameraFunctionDir  = "uvc.usb0"
)

type CameraFrame struct {
	Name   string
	Width  int
	Height int
}

var CameraFrames = []CameraFrame{
	{Name: "720p", Width: 1280, Height: 720},
	{Name: "480p", Width: 640, Height: 480},
	{Name: "360p", Width: 640, Height: 360},
}

var CameraFrameIntervals = []uint32{333333, 666666}

func (f CameraFrame) MaxSize() int {
	return f.Width * f.Height / 2
}

func cameraPath(parts ...string) []string {
	return append([]string{"functions", cameraFunctionDir}, parts...)
}

func (u *UsbGadget) CameraInterfaces() (control, streaming uint8, err error) {
	read := func(part string) (uint8, error) {
		b, err := os.ReadFile(joinPath(u.kvmGadgetPath, cameraPath(part, "bInterfaceNumber")))
		if err != nil {
			return 0, err
		}
		n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 0, 8)
		return uint8(n), err
	}
	if control, err = read("control"); err != nil {
		return 0, 0, err
	}
	streaming, err = read("streaming")
	return control, streaming, err
}

func cameraFrameAttrs(f CameraFrame) gadgetAttributes {
	intervals := make([]string, len(CameraFrameIntervals))
	for i, v := range CameraFrameIntervals {
		intervals[i] = fmt.Sprint(v)
	}
	bitsPerFrame := f.MaxSize() * 8
	return gadgetAttributes{
		"wWidth":                    fmt.Sprint(f.Width),
		"wHeight":                   fmt.Sprint(f.Height),
		"dwMaxVideoFrameBufferSize": fmt.Sprint(f.MaxSize()),
		"dwDefaultFrameInterval":    fmt.Sprint(CameraFrameIntervals[0]),
		"dwFrameInterval":           strings.Join(intervals, "\n"),
		"dwMinBitRate":              fmt.Sprint(bitsPerFrame),
		"dwMaxBitRate":              fmt.Sprint(bitsPerFrame * 30),
	}
}

func withCameraConfigItems(items map[string]gadgetConfigItem) map[string]gadgetConfigItem {
	maps.Copy(items, map[string]gadgetConfigItem{
		"camera_control_header": {order: 2100, path: cameraPath("control", "header", "h")},
		"camera_control_fs": {order: 2101, path: cameraPath("control", "class", "fs"),
			links: map[string][]string{"h": cameraPath("control", "header", "h")}},
		"camera_control_ss": {order: 2102, path: cameraPath("control", "class", "ss"),
			links: map[string][]string{"h": cameraPath("control", "header", "h")}},
		"camera_streaming_header": {order: 2120, path: cameraPath("streaming", "header", "h"),
			links: map[string][]string{"m": cameraPath("streaming", "mjpeg", "m")}},
		"camera_streaming_fs": {order: 2121, path: cameraPath("streaming", "class", "fs"),
			links: map[string][]string{"h": cameraPath("streaming", "header", "h")}},
		"camera_streaming_hs": {order: 2122, path: cameraPath("streaming", "class", "hs"),
			links: map[string][]string{"h": cameraPath("streaming", "header", "h")}},
		"camera_streaming_ss": {order: 2123, path: cameraPath("streaming", "class", "ss"),
			links: map[string][]string{"h": cameraPath("streaming", "header", "h")}},
		"camera": {
			order:      3100,
			device:     cameraFunctionDir,
			path:       cameraPath(),
			configPath: []string{cameraFunctionDir},
			attrs: gadgetAttributes{
				"streaming_maxpacket": fmt.Sprint(CameraMaxPacket),
				"streaming_interval":  "1",
				"function_name":       CameraFunctionName,
			},
			in: []endpointUse{endpointIdle, endpointData},
		},
	})
	for i, f := range CameraFrames {
		items["camera_frame_"+f.Name] = gadgetConfigItem{
			order: uint(2110 + i),
			path:  cameraPath("streaming", "mjpeg", "m", f.Name),
			attrs: cameraFrameAttrs(f),
		}
	}
	return items
}

func isCameraItem(key string) bool {
	return key == "camera" || strings.HasPrefix(key, "camera_")
}
