package kvm

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jetkvm/kvm/internal/netbird"
	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/jetkvm/kvm/internal/tailscale"
)

func TestHostAllowed(t *testing.T) {
	own := []string{"localhost", "jetkvm-1a2b", "jetkvm-1a2b.local", "jetkvm-1a2b.fritz.box", "kvm.tail1234.ts.net."}
	cases := []struct {
		host string
		want bool
	}{
		{"192.168.1.102", true},
		{"192.168.1.102:8080", true},
		{"100.101.102.103", true},
		{"[fd7a:115c:a1e0::1]", true},
		{"[2001:db8::1]:443", true},
		{"[fe80::1%25eth0]", true},
		{"[fe80::1%eth0]:80", true},
		{"[::1]", true},
		{"[::ffff:192.168.1.102]", true},
		{"[192.168.1.102]", false},
		{"[fe80::1", false},
		{"[::1]80", false},
		{"[::1]:", false},
		{"jetkvm-1a2b", true},
		{"jetkvm-1a2b.local", true},
		{"JETKVM-1A2B.Local", true},
		{"jetkvm-1a2b.local.", true},
		{"jetkvm-1a2b.local.:80", true},
		{"jetkvm-1a2b.fritz.box", true},
		{"kvm.tail1234.ts.net", true},
		{"localhost:5173", true},
		{"jetkvm-1a2b.other.example", false},
		{"jetkvm-1a2b.local.other.example", false},
		{"jetkvm-1a2bc", false},
		{"other.example", false},
		{"", false},
		{".", false},
		{":80", false},
		{"jetkvm-1a2b:", false},
		{"jetkvm-1a2b:http", false},
		{"jetkvm-1a2b:80:80", false},
	}
	for _, tc := range cases {
		if got := hostAllowed(tc.host, own); got != tc.want {
			t.Errorf("hostAllowed(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestDHCPHostNamesFollowTheLease(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	lease := &types.DHCPLease{
		IPAddress:   net.ParseIP("10.1.1.107"),
		HostName:    "jetkvm1",
		Domain:      "wl.lan",
		LeaseExpiry: &future,
	}
	check := func(host string, want bool) {
		t.Helper()
		names := appendDHCPHostNames([]string{"configured"}, lease)
		if got := hostAllowed(host, names); got != want {
			t.Errorf("Host %q with names %q: allowed = %v, want %v", host, names, got, want)
		}
	}
	check("jetkvm1", true)
	check("JETKVM1.wl.lan.:8080", true)
	check("wl.lan", false)
	check("jetkvm1.local", false)
	check("other.wl.lan", false)
	check("jetkvm1.wl.lan.example", false)

	lease.HostName = "rack2.wl.lan."
	check("jetkvm1", false)
	check("jetkvm1.wl.lan", false)
	check("rack2.wl.lan", true)
	check("rack2.wl.lan.wl.lan", false)
	lease.LeaseExpiry = &past
	check("rack2.wl.lan", false)
	lease.LeaseExpiry = nil
	check("rack2.wl.lan", false)
	lease = nil
	check("rack2.wl.lan", false)
	check("configured", true)
}

func TestInvalidDHCPHostNames(t *testing.T) {
	expiry := time.Now().Add(time.Hour)
	lease := &types.DHCPLease{IPAddress: net.ParseIP("10.1.1.107"), Domain: "wl.lan", LeaseExpiry: &expiry}
	for _, name := range []string{"", "*.wl.lan", "rack:80", "a..b", "-rack", "10.1.1.1", "rack/other"} {
		lease.HostName = name
		if names := appendDHCPHostNames(nil, lease); len(names) != 0 {
			t.Errorf("DHCP hostname %q added %q", name, names)
		}
	}
	lease.HostName = "rack"
	lease.Domain = "wl.lan other.example"
	if names := appendDHCPHostNames(nil, lease); !slices.Equal(names, []string{"rack"}) {
		t.Errorf("invalid DHCP domain added names %q", names)
	}
}

func TestTailscaleNamesFollowTheTailnet(t *testing.T) {
	setupSessionTimeoutTest(t, "noPassword", 0)
	t.Cleanup(func() { tailscaleHostNames.Store(nil) })
	loggedIn := &tailscale.Status{
		Running:     true,
		CertDomains: []string{"jetkvm-1a2b.tail1234.ts.net"},
		Self:        &tailscale.Peer{HostName: "jetkvm-1a2b", DNSName: "rack-kvm.tail1234.ts.net."},
	}
	setTailscaleHostNames(loggedIn)
	for _, host := range []string{"rack-kvm.tail1234.ts.net", "rack-kvm", "jetkvm-1a2b.tail1234.ts.net"} {
		if !hostAllowed(host, ownHostNames()) {
			t.Errorf("%s is refused while the KVM is in the tailnet", host)
		}
	}

	setTailscaleHostNames(&tailscale.Status{Running: false, Self: loggedIn.Self})
	if hostAllowed("rack-kvm.tail1234.ts.net", ownHostNames()) {
		t.Error("the Tailscale name is still accepted after Tailscale stopped")
	}
}

func TestNetbirdNamesFollowTheNetwork(t *testing.T) {
	setupSessionTimeoutTest(t, "noPassword", 0)
	t.Cleanup(func() { netbirdHostNames.Store(nil) })

	netbirdStatusChanged(netbird.Status{State: netbird.StateConnected, DNSName: "rack-kvm.netbird.cloud"})
	for _, host := range []string{"rack-kvm.netbird.cloud", "rack-kvm"} {
		if !hostAllowed(host, ownHostNames()) {
			t.Errorf("%s is refused while the KVM is in the network", host)
		}
	}

	netbirdStatusChanged(netbird.Status{State: netbird.StateNeedsLogin})
	if hostAllowed("rack-kvm.netbird.cloud", ownHostNames()) {
		t.Error("the NetBird name is still accepted after the login ended")
	}
}

func hostRefusal(t *testing.T, rec *httptest.ResponseRecorder, host string) {
	t.Helper()
	expectStatus(t, rec, http.StatusMisdirectedRequest, host)
	if strings.Contains(rec.Body.String(), host) {
		t.Fatalf("the refusal repeats the Host %q: %s", host, rec.Body.String())
	}
}

func TestForeignHostGetsHelpPageOrHint(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)

	rec := st.serve(webRequest{method: http.MethodGet, target: "/", host: "kvm.other.example", accept: "text/html,application/xhtml+xml"})
	hostRefusal(t, rec, "kvm.other.example")
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("page load: Content-Type %q", got)
	}
	if !strings.Contains(rec.Body.String(), "Other names for this JetKVM") {
		t.Fatalf("the help page does not say where to add the name: %s", rec.Body.String())
	}

	rec = st.serve(webRequest{method: http.MethodGet, target: "/device/status", host: "kvm.other.example:80"})
	hostRefusal(t, rec, "kvm.other.example")
	var answer struct{ Error, Hint string }
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || answer.Error == "" || answer.Hint == "" {
		t.Fatalf("API answer %q: want JSON with error and hint (%v)", rec.Body.String(), err)
	}
}

func TestForeignHostCannotSetUpTheDevice(t *testing.T) {
	st := setupSessionTimeoutTest(t, "", 0)
	config.HashedPassword = ""
	setup := webRequest{
		method:      http.MethodPost,
		target:      "/device/setup",
		host:        "kvm.other.example",
		origin:      "http://kvm.other.example",
		contentType: "application/json",
		body:        `{"localAuthMode":"password","password":"chosen by another site"}`,
	}
	hostRefusal(t, st.serve(setup), "kvm.other.example")
	if config.LocalAuthMode != "" || config.HashedPassword != "" {
		t.Fatal("a page under a foreign name set the device up")
	}

	setup.host, setup.origin = "192.168.1.102", "http://192.168.1.102"
	expectStatus(t, st.serve(setup), http.StatusOK, "setup at the IP address")
}

func TestHostCheckRefusesWhatTheOriginCheckLetsThrough(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	config.HashedPassword = ""
	setPassword := webRequest{
		method:      http.MethodPost,
		target:      "/auth/password-local",
		host:        "kvm.other.example",
		origin:      "http://kvm.other.example",
		contentType: "application/json",
		body:        `{"password":"chosen by another site"}`,
	}
	hostRefusal(t, st.serve(setPassword), "kvm.other.example")

	setPassword.host = "kvm.local"
	expectStatus(t, st.serve(setPassword), http.StatusForbidden, "own name, Origin of another site")
	if config.HashedPassword != "" {
		t.Fatal("a refused request set a password")
	}

	setPassword.origin = "http://kvm.local"
	expectStatus(t, st.serve(setPassword), http.StatusCreated, "own name, own Origin")
}

func TestForeignHostWorksWithAPassword(t *testing.T) {
	st := setupSessionTimeoutTest(t, "password", 0)
	rec := st.serve(webRequest{method: http.MethodGet, target: "/device/status", host: "kvm.example.com"})
	expectStatus(t, rec, http.StatusOK, "foreign name with a password")
}

func TestAddedNameWorksAtOnce(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	status := webRequest{method: http.MethodGet, target: "/device/status", host: "kvm.example.com"}
	hostRefusal(t, st.serve(status), "kvm.example.com")

	names, err := rpcSetExtraHostnames([]string{"KVM.Example.com.", " rack-3 "})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"kvm.example.com", "rack-3"}; !slices.Equal(names, want) {
		t.Fatalf("stored %q, want %q", names, want)
	}
	expectStatus(t, st.serve(status), http.StatusOK, "added name")
	status.host = "RACK-3:8080"
	expectStatus(t, st.serve(status), http.StatusOK, "added name in upper case with a port")
}

func TestSetExtraHostnamesRefusesInvalidNames(t *testing.T) {
	setupSessionTimeoutTest(t, "noPassword", 0)
	stored := []string{"kvm.example.com"}
	config.ExtraHostnames = stored
	invalid := [][]string{
		{"bad_name"},
		{"kvm.example.com", "-rack"},
		{"rack-"},
		{"a..b"},
		{".a"},
		{"192.168.1.102"},
		{"kvm.example.com:8080"},
		{"[::1]"},
		{"fe80::1"},
		{""},
		{strings.Repeat("a", 64) + ".example"},
		{strings.Repeat("abcdefg.", 15) + "abcdefgh"},
		{"a", "b", "c", "d", "e", "f", "g", "h", "i"},
	}
	for _, names := range invalid {
		if _, err := rpcSetExtraHostnames(names); err == nil {
			t.Errorf("setExtraHostnames(%q) was accepted", names)
		}
		if !slices.Equal(config.ExtraHostnames, stored) {
			t.Fatalf("setExtraHostnames(%q) changed the stored names to %q", names, config.ExtraHostnames)
		}
	}
	if _, err := rpcSetExtraHostnames([]string{strings.Repeat("a", 63) + "." + strings.Repeat("b", 63)}); err != nil {
		t.Errorf("a name of 127 characters was refused: %v", err)
	}
	if names, err := rpcSetExtraHostnames(nil); err != nil || names == nil || len(names) != 0 {
		t.Errorf("clearing the list: got %q, %v", names, err)
	}
}

func TestSignalingWebSocketRefusesForeignHost(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	srv := httptest.NewServer(st.router)
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + localSignalingPath

	conn, resp, err := websocket.Dial(testContext(t), url, &websocket.DialOptions{Host: "kvm.other.example"})
	if err == nil {
		_ = conn.CloseNow()
		t.Fatal("the signaling WebSocket opened under a foreign name")
	}
	if resp == nil || resp.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("handshake under a foreign name: got %v, want status 421", resp)
	}
}

func TestSignalingRechecksHost(t *testing.T) {
	for _, kind := range []string{"offer", "new-ice-candidate"} {
		t.Run(kind, func(t *testing.T) {
			st := setupSessionTimeoutTest(t, "noPassword", 0)
			server := st.signalingServer()
			setExtraHostnames([]string{"rack.wl.lan"})
			ctx := testContext(t)
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+localSignalingPath,
				&websocket.DialOptions{Host: "rack.wl.lan"})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			if _, _, err := conn.Read(ctx); err != nil {
				t.Fatal(err)
			}
			setExtraHostnames(nil)
			if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"`+kind+`","data":{}}`)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != signalingStatusUnknownHost {
				t.Fatalf("signaling after hostname removal: got %v, want unknown host", err)
			}
		})
	}
}

func TestTailscaleScriptInstallNamesAreAccepted(t *testing.T) {
	setupSessionTimeoutTest(t, "noPassword", 0)
	installed, exec := tailscale.CheckInstalled, tailscale.ExecCommand
	t.Cleanup(func() {
		tailscale.CheckInstalled, tailscale.ExecCommand = installed, exec
		tailscaleHostNames.Store(nil)
	})
	tailscale.CheckInstalled = func() bool { return true }
	tailscale.ExecCommand = func(args ...string) ([]byte, error) {
		return []byte(`{"BackendState":"Running","Self":{"HostName":"jetkvm-1a2b","DNSName":"rack-kvm.tail1234.ts.net.","TailscaleIPs":["100.101.102.103"]}}`), nil
	}

	readTailscaleNamesWithoutNode()
	if !hostAllowed("rack-kvm.tail1234.ts.net", ownHostNames()) {
		t.Fatal("the MagicDNS name of the /userdata/tailscale installation is refused")
	}

	tailscale.CheckInstalled = func() bool { return false }
	readTailscaleNamesWithoutNode()
	if hostAllowed("rack-kvm.tail1234.ts.net", ownHostNames()) {
		t.Fatal("the MagicDNS name is still accepted after the installation was removed")
	}
}

func TestRequestsDoNotWaitForASaveOfTheNames(t *testing.T) {
	st := setupSessionTimeoutTest(t, "noPassword", 0)
	configLock.Lock()
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		_, _ = rpcSetExtraHostnames([]string{"kvm.local", "example.com", "rack-3"})
	}()
	t.Cleanup(func() {
		configLock.Unlock()
		<-saved
	})
	time.Sleep(200 * time.Millisecond)

	answered := make(chan *httptest.ResponseRecorder)
	go func() {
		answered <- st.serve(webRequest{method: http.MethodGet, target: "/device/status", host: "192.168.1.102"})
	}()
	select {
	case rec := <-answered:
		expectStatus(t, rec, http.StatusOK, "request during a save of the names")
	case <-time.After(2 * time.Second):
		t.Fatal("a request waited for the save of the names")
	}
}
