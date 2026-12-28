package kvm

import (
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/rs/zerolog"
)

func ErrorfL(l *zerolog.Logger, format string, err error, args ...any) error {
	return logging.ErrorfL(l, format, err, args...)
}

var (
	logger          = logging.GetSubsystemLogger("jetkvm")
	failsafeLogger  = logging.GetSubsystemLogger("failsafe")
	networkLogger   = logging.GetSubsystemLogger("network")
	cloudLogger     = logging.GetSubsystemLogger("cloud")
	websocketLogger = logging.GetSubsystemLogger("websocket")
	webrtcLogger    = logging.GetSubsystemLogger("webrtc")
	nativeLogger    = logging.GetSubsystemLogger("native")
	nbdLogger       = logging.GetSubsystemLogger("nbd")
	timesyncLogger  = logging.GetSubsystemLogger("timesync")
	jsonRpcLogger   = logging.GetSubsystemLogger("jsonrpc")
	hidRPCLogger    = logging.GetSubsystemLogger("hidrpc")
	watchdogLogger  = logging.GetSubsystemLogger("watchdog")
	websecureLogger = logging.GetSubsystemLogger("websecure")
	otaLogger       = logging.GetSubsystemLogger("ota")
	serialLogger    = logging.GetSubsystemLogger("serial")
	terminalLogger  = logging.GetSubsystemLogger("terminal")
	cdcACMLogger    = logging.GetSubsystemLogger("cdcacm")
	displayLogger   = logging.GetSubsystemLogger("display")
	audioLogger     = logging.GetSubsystemLogger("audio")
	cameraLogger    = logging.GetSubsystemLogger("camera")
	micLogger       = logging.GetSubsystemLogger("microphone")
	wolLogger       = logging.GetSubsystemLogger("wol")
	usbLogger       = logging.GetSubsystemLogger("usb")
	tailscaleLogger = logging.GetSubsystemLogger("tailscale")
	netbirdLogger   = logging.GetSubsystemLogger("netbird")
	apiLogger       = logging.GetSubsystemLogger("api")
	wireguardLogger = logging.GetSubsystemLogger("wireguard")
	// external components
	ginLogger = logging.GetSubsystemLogger("gin")
)
