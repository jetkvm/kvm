package usbgadget

var audioConfig = gadgetConfigItem{
	order:      2500,
	device:     "uac1.usb0",
	path:       []string{"functions", "uac1.usb0"},
	configPath: []string{"uac1.usb0"},
	attrs:      audioAttrs(Devices{Audio: true}, false),
}

func audioFunctionEnabled(d Devices) bool {
	return d.Audio || d.Microphone
}

func audioAttrs(d Devices, status bool) gadgetAttributes {
	flag := func(on bool) string {
		if on {
			return "1"
		}
		return "0"
	}
	captureMask := "0"
	if d.Audio {
		captureMask = "3"
	}
	attrs := gadgetAttributes{
		// The name the host shows for the audio device, the kernel's own
		// default being "Source/Sink"; loadGadgetConfig sets it to the product
		// name. The kernel drops the last character of a write without a
		// trailing newline.
		"function_name":    "JetKVM USB Emulation Device\n",
		"c_chmask":         captureMask,
		"c_srate":          "48000",
		"c_ssize":          "2",
		"p_chmask":         "0",
		"c_mute_present":   "0",
		"c_volume_present": "0",
		"p_mute_present":   flag(status),
		"p_volume_present": flag(status),
	}
	if d.Microphone {
		attrs["p_chmask"] = "1"
		attrs["p_srate"] = "16000"
		attrs["p_ssize"] = "2"
	}
	return attrs
}

func audioEndpoints(d Devices, status bool) []endpointUse {
	var in []endpointUse
	if status {
		in = append(in, endpointIdle)
	}
	if d.Microphone {
		in = append(in, endpointData)
	}
	return in
}
