package kvm

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/jetkvm/kvm/internal/tailscale"
)

const (
	maxExtraHostnames     = 8
	maxHostnameLength     = 127
	maxHostnameLabelBytes = 63
)

const hostRefusalHint = "Open the KVM by its IP address and add this name in " +
	"Settings > Password and HTTPS > Other names for this JetKVM, or set a password. " +
	"The screen of the KVM shows the IP address."

const hostRefusalPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>This KVM does not answer to this name</title>
<style>body{font-family:system-ui,sans-serif;line-height:1.5;max-width:36rem;margin:3rem auto;padding:0 1rem}</style>
</head>
<body>
<h1>This KVM does not answer to this name</h1>
<p>This JetKVM has no password. A malicious website could point its own name at your JetKVM and use your browser to control it. To prevent this, JetKVM rejects requests for names it does not recognize.</p>
<p>To use this name:</p>
<ol>
<li>Open the KVM by its IP address. The screen of the KVM shows the IP address. If the first setup starts, complete it.</li>
<li>Go to Settings &gt; Password and HTTPS &gt; Other names for this JetKVM.</li>
<li>Add the name, and save.</li>
</ol>
<p>Or set a password in Settings &gt; Password and HTTPS. With a password, each name works.</p>
</body>
</html>
`

var (
	tailscaleHostNames atomic.Pointer[[]string]
	netbirdHostNames   atomic.Pointer[[]string]
	extraHostnamesMu   sync.Mutex
	extraHostnamesSave sync.Mutex
)

func hostNamesMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.LocalAuthMode == "password" || hostAllowed(c.Request.Host, ownHostNames()) {
			c.Next()
			return
		}
		c.Header("Cache-Control", "no-cache")
		if isPageLoad(c.Request) {
			c.Data(http.StatusMisdirectedRequest, "text/html; charset=utf-8", []byte(hostRefusalPage))
		} else {
			c.PureJSON(http.StatusMisdirectedRequest, gin.H{"error": "Unknown host", "hint": hostRefusalHint})
		}
		c.Abort()
	}
}

func ownHostNames() []string {
	names := []string{"localhost"}
	if networkManager != nil {
		for _, name := range []string{networkManager.Hostname(), networkManager.FQDN()} {
			names = append(names, name)
			if !strings.HasSuffix(name, ".local") {
				names = append(names, name+".local")
			}
		}
		if iface, err := networkManager.GetInterface(NetIfName); err == nil {
			names = appendDHCPHostNames(names, iface.DHCPLease4())
		}
	}
	for _, vpnNames := range []*[]string{tailscaleHostNames.Load(), netbirdHostNames.Load()} {
		if vpnNames != nil {
			names = append(names, *vpnNames...)
		}
	}
	extraHostnamesMu.Lock()
	defer extraHostnamesMu.Unlock()
	return append(names, config.ExtraHostnames...)
}

func appendDHCPHostNames(names []string, lease *types.DHCPLease) []string {
	if lease == nil || lease.IPAddress.To4() == nil || lease.LeaseExpiry == nil || !time.Now().Before(*lease.LeaseExpiry) {
		return names
	}
	host, ok := normalizeHostname(lease.HostName)
	if !ok {
		return names
	}
	names = append(names, host)
	// DHCP option 12 can already contain a fully qualified name.
	if !strings.Contains(host, ".") && lease.Domain != "" {
		if fqdn, ok := normalizeHostname(host + "." + lease.Domain); ok {
			names = append(names, fqdn)
		}
	}
	return names
}

func hostAllowed(host string, names []string) bool {
	name, port := host, ""
	bracketed := strings.HasPrefix(host, "[")
	if bracketed {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return false
		}
		name, port = host[1:end], host[end+1:]
	} else if colon := strings.IndexByte(host, ':'); colon >= 0 {
		name, port = host[:colon], host[colon:]
	}
	if port != "" && (!strings.HasPrefix(port, ":") || !validPort(port[1:])) {
		return false
	}
	if bracketed {
		address, _, _ := strings.Cut(name, "%")
		addr, err := netip.ParseAddr(address)
		return err == nil && addr.Is6()
	}
	if addr, err := netip.ParseAddr(name); err == nil && addr.Is4() {
		return true
	}
	name = strings.TrimSuffix(name, ".")
	if name == "" {
		return false
	}
	return slices.ContainsFunc(names, func(own string) bool {
		own = strings.TrimSuffix(own, ".")
		return own != "" && strings.EqualFold(name, own)
	})
}

func validPort(port string) bool {
	if port == "" || len(port) > 5 {
		return false
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func setTailscaleHostNames(status *tailscale.Status) {
	var names []string
	if status != nil && status.Running {
		names = append(names, status.CertDomains...)
		if self := status.Self; self != nil {
			dnsName := strings.TrimSuffix(self.DNSName, ".")
			machine, _, _ := strings.Cut(dnsName, ".")
			names = append(names, self.HostName, dnsName, machine)
		}
	}
	tailscaleHostNames.Store(&names)
}

func setNetbirdHostNames(dnsName string) {
	machine, _, _ := strings.Cut(dnsName, ".")
	netbirdHostNames.Store(&[]string{dnsName, machine})
}

func normalizeHostname(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if name == "" || len(name) > maxHostnameLength {
		return "", false
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return "", false
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > maxHostnameLabelBytes || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return "", false
			}
		}
	}
	return name, true
}

func rpcGetExtraHostnames() []string {
	extraHostnamesMu.Lock()
	defer extraHostnamesMu.Unlock()
	return append([]string{}, config.ExtraHostnames...)
}

func rpcSetExtraHostnames(hostnames []string) ([]string, error) {
	if len(hostnames) > maxExtraHostnames {
		return nil, fmt.Errorf("at most %d other names", maxExtraHostnames)
	}
	names := make([]string, 0, len(hostnames))
	for _, hostname := range hostnames {
		name, ok := normalizeHostname(hostname)
		if !ok {
			return nil, fmt.Errorf("%q is not a valid name: a name has letters, digits and hyphens in dot-separated labels of at most %d characters, at most %d characters in all, and is not an IP address", hostname, maxHostnameLabelBytes, maxHostnameLength)
		}
		names = append(names, name)
	}
	extraHostnamesSave.Lock()
	defer extraHostnamesSave.Unlock()
	previous := config.ExtraHostnames
	setExtraHostnames(names)
	if err := SaveConfig(); err != nil {
		setExtraHostnames(previous)
		return nil, fmt.Errorf("failed to save the names: %w", err)
	}
	return append([]string{}, names...), nil
}

func setExtraHostnames(names []string) {
	extraHostnamesMu.Lock()
	config.ExtraHostnames = names
	extraHostnamesMu.Unlock()
}
