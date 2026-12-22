//go:build linux && arm && cgo

// TODO: use a generator to generate the cgo code for the native functions
// there's too much boilerplate code to write manually

package native

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"github.com/rs/zerolog"
)

/*
#cgo LDFLAGS: -Lcgo/lib -ljknative -llvgl
#cgo CFLAGS: -Icgo/include
#include "ctrl.h"
#include <stdlib.h>

typedef const char cchar_t;
typedef const uint8_t cuint8_t;

extern void jetkvm_go_log_handler(int level, cchar_t *filename, cchar_t *funcname, int line, cchar_t *message);
static inline void jetkvm_cgo_setup_log_handler() {
    jetkvm_set_log_handler(&jetkvm_go_log_handler);
}

extern void jetkvm_go_video_state_handler(jetkvm_video_state_t *state);
static inline void jetkvm_cgo_setup_video_state_handler() {
    jetkvm_set_video_state_handler(&jetkvm_go_video_state_handler);
}

extern void jetkvm_go_video_handler(cuint8_t *frame, ssize_t len, uint64_t pts_us, int codec);
static inline void jetkvm_cgo_setup_video_handler() {
    jetkvm_set_video_handler(&jetkvm_go_video_handler);
}

extern void jetkvm_go_jpeg_handler(cuint8_t *frame, ssize_t len, uint64_t pts_us);
static inline void jetkvm_cgo_setup_jpeg_handler() {
    jetkvm_set_jpeg_handler(&jetkvm_go_jpeg_handler);
}

extern void jetkvm_go_indev_handler(int code);
static inline void jetkvm_cgo_setup_indev_handler() {
    jetkvm_set_indev_handler(&jetkvm_go_indev_handler);
}

extern void jetkvm_go_rpc_handler(cchar_t *method, cchar_t *params);
static inline void jetkvm_cgo_setup_rpc_handler() {
    jetkvm_set_rpc_handler(&jetkvm_go_rpc_handler);
}
*/
import "C"

var (
	cgoLock sync.Mutex
)

//export jetkvm_go_video_state_handler
func jetkvm_go_video_state_handler(state *C.jetkvm_video_state_t) {
	videoState := VideoState{
		Ready:          bool(state.ready),
		Streaming:      VideoStreamingStatus(state.streaming),
		Error:          C.GoString(state.error),
		Width:          int(state.width),
		Height:         int(state.height),
		FramePerSecond: float64(state.frame_per_second),
	}
	videoStateChan <- videoState
}

//export jetkvm_go_log_handler
func jetkvm_go_log_handler(level C.int, filename *C.cchar_t, funcname *C.cchar_t, line C.int, message *C.cchar_t) {
	logMessage := nativeLogMessage{
		Level:    zerolog.Level(level),
		Message:  C.GoString(message),
		File:     C.GoString(filename),
		FuncName: C.GoString(funcname),
		Line:     int(line),
	}

	logChan <- logMessage
}

//export jetkvm_go_video_handler
func jetkvm_go_video_handler(frame *C.cuint8_t, len C.ssize_t, ptsUs C.uint64_t, codec C.int) {
	videoFrameChan <- videoFrame{
		data:  C.GoBytes(unsafe.Pointer(frame), C.int(len)),
		pts:   time.Duration(ptsUs) * time.Microsecond,
		codec: int(codec),
	}
}

//export jetkvm_go_jpeg_handler
func jetkvm_go_jpeg_handler(frame *C.cuint8_t, len C.ssize_t, ptsUs C.uint64_t) {
	videoFrameChan <- videoFrame{
		data: C.GoBytes(unsafe.Pointer(frame), C.int(len)),
		pts:  time.Duration(ptsUs) * time.Microsecond,
		jpeg: true,
	}
}

//export jetkvm_go_indev_handler
func jetkvm_go_indev_handler(code C.int) {
	indevEventChan <- int(code)
}

//export jetkvm_go_rpc_handler
func jetkvm_go_rpc_handler(method *C.cchar_t, params *C.cchar_t) {
	rpcEventChan <- C.GoString(method)
}

var eventCodeToNameMap = map[int]string{}

func uiEventCodeToName(code int) string {
	name, ok := eventCodeToNameMap[code]
	if !ok {
		cCode := C.int(code)
		cName := C.jetkvm_ui_event_code_to_name(cCode)
		name = C.GoString(cName)
		eventCodeToNameMap[code] = name
	}

	return name
}

func setUpNativeHandlers() error {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	C.jetkvm_cgo_setup_log_handler()
	C.jetkvm_cgo_setup_video_state_handler()
	C.jetkvm_cgo_setup_video_handler()
	C.jetkvm_cgo_setup_jpeg_handler()
	C.jetkvm_cgo_setup_indev_handler()
	C.jetkvm_cgo_setup_rpc_handler()
	return nil
}

func uiInit(rotation uint16) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	cRotation := C.u_int16_t(rotation)

	C.jetkvm_ui_init(cRotation)
}

func uiTick() uint32 {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	return uint32(C.jetkvm_ui_tick())
}

func videoInit(factor float64) error {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	factorC := C.float(factor)

	ret := C.jetkvm_video_init(factorC)
	if ret != 0 {
		return fmt.Errorf("failed to initialize video: %d", ret)
	}
	return nil
}

func videoShutdown() {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	C.jetkvm_video_shutdown()
}

func videoSetTransport(sockFd, ringFd int) error {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	if ret := C.jetkvm_video_set_transport(C.int(sockFd), C.int(ringFd)); ret != 0 {
		return fmt.Errorf("failed to initialize video transport: %d", int(ret))
	}
	return nil
}

func videoStart() {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	C.jetkvm_video_start()
}

func videoStop() {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	C.jetkvm_video_stop()
}

func videoRequestKeyframe() {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	C.jetkvm_video_request_keyframe()
}

func videoGetStreamingStatus() VideoStreamingStatus {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	isStreaming := C.jetkvm_video_get_streaming_status()

	return VideoStreamingStatus(isStreaming)
}

func videoSnapshot(opts SnapshotOptions) (*Snapshot, error) {
	var request C.jetkvm_video_snapshot_request_t
	request.crop_x = C.uint32_t(opts.CropX)
	request.crop_y = C.uint32_t(opts.CropY)
	request.crop_width = C.uint32_t(opts.CropWidth)
	request.crop_height = C.uint32_t(opts.CropHeight)
	request.max_width = C.uint32_t(opts.MaxWidth)
	request.max_height = C.uint32_t(opts.MaxHeight)
	request.fingerprint_only = C.bool(opts.FingerprintOnly)
	request.timeout_ms = C.int(opts.Timeout.Milliseconds())
	if !opts.FingerprintOnly {
		request.out = (*C.uint8_t)(C.malloc(C.size_t(C.jetkvm_video_snapshot_max_bytes(&request))))
		defer C.free(unsafe.Pointer(request.out))
	}

	var result C.jetkvm_video_snapshot_result_t
	switch C.jetkvm_video_snapshot(&request, &result) {
	case C.JETKVM_VIDEO_SNAPSHOT_OK:
	case C.JETKVM_VIDEO_SNAPSHOT_NO_FRAME:
		return nil, ErrSnapshotNoFrame
	case C.JETKVM_VIDEO_SNAPSHOT_BAD_REGION:
		return nil, errors.New("the region is outside the screen")
	default:
		return nil, errors.New("the snapshot encoder failed")
	}

	snapshot := &Snapshot{
		SourceWidth:  int(result.source_width),
		SourceHeight: int(result.source_height),
		Width:        int(result.width),
		Height:       int(result.height),
		Fingerprint:  uint64(result.fingerprint),
	}
	if !opts.FingerprintOnly {
		snapshot.JPEG = C.GoBytes(unsafe.Pointer(request.out), C.int(result.len))
	}
	return snapshot, nil
}

func videoSetJPEGStream(stream JPEGStream) {
	C.jetkvm_video_set_jpeg_stream(C.bool(stream.Enabled), C.uint32_t(stream.FPS), C.uint32_t(stream.Quality))
}

func videoLogStatus() string {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	logStatus := C.jetkvm_video_log_status()
	defer C.free(unsafe.Pointer(logStatus))

	return C.GoString(logStatus)
}

func uiSetVar(name string, value string) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	nameCStr := C.CString(name)
	defer C.free(unsafe.Pointer(nameCStr))

	valueCStr := C.CString(value)
	defer C.free(unsafe.Pointer(valueCStr))

	C.jetkvm_ui_set_var(nameCStr, valueCStr)
}

func uiGetVar(name string) string {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	nameCStr := C.CString(name)
	defer C.free(unsafe.Pointer(nameCStr))

	return C.GoString(C.jetkvm_ui_get_var(nameCStr))
}

func uiSwitchToScreen(screen string) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	screenCStr := C.CString(screen)
	defer C.free(unsafe.Pointer(screenCStr))
	C.jetkvm_ui_load_screen(screenCStr)
}

func uiGetCurrentScreen() string {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	screenCStr := C.jetkvm_ui_get_current_screen()
	return C.GoString(screenCStr)
}

func uiObjAddState(objName string, state string) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))
	stateCStr := C.CString(state)
	defer C.free(unsafe.Pointer(stateCStr))
	C.jetkvm_ui_add_state(objNameCStr, stateCStr)
	return true, nil
}

func uiObjClearState(objName string, state string) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))
	stateCStr := C.CString(state)
	defer C.free(unsafe.Pointer(stateCStr))
	C.jetkvm_ui_clear_state(objNameCStr, stateCStr)
	return true, nil
}

func uiGetLVGLVersion() string {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	return C.GoString(C.jetkvm_ui_get_lvgl_version())
}

// TODO: use Enum instead of string but it's not a hot path and performance is not a concern now
func uiObjAddFlag(objName string, flag string) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))
	flagCStr := C.CString(flag)
	defer C.free(unsafe.Pointer(flagCStr))
	C.jetkvm_ui_add_flag(objNameCStr, flagCStr)
	return true, nil
}

func uiObjClearFlag(objName string, flag string) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))
	flagCStr := C.CString(flag)
	defer C.free(unsafe.Pointer(flagCStr))
	C.jetkvm_ui_clear_flag(objNameCStr, flagCStr)
	return true, nil
}

func uiObjHide(objName string) (bool, error) {
	return uiObjAddFlag(objName, "LV_OBJ_FLAG_HIDDEN")
}

func uiObjShow(objName string) (bool, error) {
	return uiObjClearFlag(objName, "LV_OBJ_FLAG_HIDDEN")
}

func uiObjSetOpacity(objName string, opacity int) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))

	C.jetkvm_ui_set_opacity(objNameCStr, C.u_int8_t(opacity))
	return true, nil
}

func uiObjFadeIn(objName string, duration uint32) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))

	C.jetkvm_ui_fade_in(objNameCStr, C.u_int32_t(duration))

	return true, nil
}

func uiObjFadeOut(objName string, duration uint32) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))

	C.jetkvm_ui_fade_out(objNameCStr, C.u_int32_t(duration))

	return true, nil
}

func uiLabelSetText(objName string, text string) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))

	textCStr := C.CString(text)
	defer C.free(unsafe.Pointer(textCStr))

	ret := C.jetkvm_ui_set_text(objNameCStr, textCStr)
	if ret < 0 {
		return false, fmt.Errorf("failed to set text: %d", ret)
	}
	return ret == 0, nil
}

func uiImgSetSrc(objName string, src string) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	objNameCStr := C.CString(objName)
	defer C.free(unsafe.Pointer(objNameCStr))

	srcCStr := C.CString(src)
	defer C.free(unsafe.Pointer(srcCStr))

	C.jetkvm_ui_set_image(objNameCStr, srcCStr)

	return true, nil
}

func uiDispSetRotation(rotation uint16) (bool, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	nativeLogger.Info().Uint16("rotation", rotation).Msg("setting rotation")

	cRotation := C.u_int16_t(rotation)

	C.jetkvm_ui_set_rotation(cRotation)
	return true, nil
}

func videoGetStreamQualityFactor() (float64, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	factor := C.jetkvm_video_get_quality_factor()
	return float64(factor), nil
}

func videoSetStreamQualityFactor(factor float64) error {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	ret := C.jetkvm_video_set_quality_factor(C.float(factor))
	if ret != 0 {
		return fmt.Errorf("failed to set quality factor: %v", factor)
	}
	return nil
}

func videoSetCodecType(codecType int) error {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	ret := C.jetkvm_video_set_codec_type(C.int(codecType))
	if ret != 0 {
		return fmt.Errorf("failed to set codec type: %v", codecType)
	}
	return nil
}

func videoGetCodecType() (int, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	return int(C.jetkvm_video_get_codec_type()), nil
}

func videoGetEDID() (string, error) {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	edidCStr := C.jetkvm_video_get_edid_hex()
	return C.GoString(edidCStr), nil
}

func videoSetEDID(edid string) error {
	cgoLock.Lock()
	defer cgoLock.Unlock()

	edidCStr := C.CString(edid)
	defer C.free(unsafe.Pointer(edidCStr))
	ret := C.jetkvm_video_set_edid(edidCStr)
	if ret != 0 {
		return fmt.Errorf("failed to set EDID: %d", ret)
	}
	return nil
}

// DO NOT USE THIS FUNCTION IN PRODUCTION
// This is only for testing purposes
func crash() {
	C.jetkvm_crash()
}
