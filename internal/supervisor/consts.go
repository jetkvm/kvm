package supervisor

// ExitRestartAfterReset requests a fresh process when the device cannot reboot
// after deleting its settings. The old process must never save them again.
const ExitRestartAfterReset = 75

const (
	EnvChildID        = "JETKVM_CHILD_ID"            // The child ID is the version of the app that is running
	EnvSubcomponent   = "JETKVM_SUBCOMPONENT"        // The subcomponent is the component that is running
	ErrorDumpDir      = "/userdata/jetkvm/crashdump" // The error dump directory is the directory where the error dumps are stored
	ErrorDumpLastFile = "last-crash.log"             // The error dump last file is the last error dump file
	ErrorDumpTemplate = "jetkvm-%s.log"              // The error dump template is the template for the error dump file
	AppLogPath        = "/userdata/jetkvm/last.log"  // The application stdout/stderr log file

	FailsafeReasonNativeMaxRestartAttemptsReached = "failsafe::native.max_restart_attempts_reached"
)
