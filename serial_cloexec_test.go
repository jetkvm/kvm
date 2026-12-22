package kvm

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"go.bug.st/serial"
)

func TestChildDoesNotInheritSerialPortDescriptors(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}

	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer tty.Close()

	port, err := openSerialPort(tty.Name(), &serial.Mode{BaudRate: 115200})
	if err != nil {
		t.Fatalf("open %s: %v", tty.Name(), err)
	}
	defer port.Close()

	child := exec.Command("sleep", "10")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()

	procDir := fmt.Sprintf("/proc/%d", child.Process.Pid)
	extraDescriptors := func() string {
		entries, err := os.ReadDir(procDir + "/fd")
		if err != nil {
			t.Fatal(err)
		}
		var extra []string
		for _, e := range entries {
			switch e.Name() {
			case "0", "1", "2":
				continue
			}
			target, _ := os.Readlink(procDir + "/fd/" + e.Name())
			extra = append(extra, e.Name()+" -> "+target)
		}
		return strings.Join(extra, ", ")
	}

	deadline := time.Now().Add(2 * time.Second)
	previous := "not read"
	for {
		comm, _ := os.ReadFile(procDir + "/comm")
		if strings.TrimSpace(string(comm)) == "sleep" {
			current := extraDescriptors()
			if current == previous {
				break
			}
			previous = current
		}
		if time.Now().After(deadline) {
			t.Fatal("child descriptors did not settle within 2 s")
		}
		time.Sleep(50 * time.Millisecond)
	}

	if extra := extraDescriptors(); extra != "" {
		t.Fatalf("child has descriptors beyond 0, 1, 2: %s", extra)
	}
}
