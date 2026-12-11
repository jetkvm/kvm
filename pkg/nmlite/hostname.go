package nmlite

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/net/idna"
)

const (
	hostnamePath = "/etc/hostname"
	hostsPath    = "/etc/hosts"
)

// SetHostname sets the system hostname and updates /etc/hosts
func (hm *ResolvConfManager) SetHostname(hostname, domain string) error {
	hostname = ToValidHostname(strings.TrimSpace(hostname))
	domain = ToValidHostname(strings.TrimSpace(domain))

	if hostname == "" {
		return fmt.Errorf("invalid hostname: %s", hostname)
	}

	hm.hostname = hostname
	hm.domain = domain

	return hm.reconcileHostname()
}

func (hm *ResolvConfManager) Domain() string {
	hm.mu.Lock()
	defer hm.mu.Unlock()
	return hm.getDomain()
}

func (hm *ResolvConfManager) Hostname() string {
	hm.mu.Lock()
	defer hm.mu.Unlock()
	return hm.getHostname()
}

func (hm *ResolvConfManager) FQDN() string {
	hm.mu.Lock()
	defer hm.mu.Unlock()
	return hm.getFQDN()
}

func (hm *ResolvConfManager) getFQDN() string {
	hostname := hm.getHostname()
	domain := hm.getDomain()

	if domain == "" {
		return hostname
	}

	return fmt.Sprintf("%s.%s", hostname, domain)
}

func (hm *ResolvConfManager) getHostname() string {
	if hm.hostname != "" {
		return hm.hostname
	}
	return "jetkvm"
}

func (hm *ResolvConfManager) getDomain() string {
	if hm.domain != "" && hm.domain != "dhcp" {
		return hm.domain
	}

	for _, iface := range hm.conf.ConfigIPv4 {
		if iface.Domain != "" {
			return iface.Domain
		}
	}

	for _, iface := range hm.conf.ConfigIPv6 {
		if iface.Domain != "" {
			return iface.Domain
		}
	}

	return "local"
}

func (hm *ResolvConfManager) reconcileHostname() error {
	hm.mu.Lock()
	domain := hm.getDomain()
	hostname := hm.hostname
	if hostname == "" {
		hostname = "jetkvm"
	}
	hm.mu.Unlock()

	fqdn := hostname
	if fqdn != "" {
		fqdn = fmt.Sprintf("%s.%s", hostname, domain)
	}

	hm.logger.Info().
		Str("hostname", hostname).
		Str("fqdn", fqdn).
		Msg("setting hostname")

	// Update /etc/hostname
	if err := hm.updateEtcHostname(hostname); err != nil {
		return fmt.Errorf("failed to update /etc/hostname: %w", err)
	}

	// Update /etc/hosts
	if err := hm.updateEtcHosts(hostname, fqdn); err != nil {
		return fmt.Errorf("failed to update /etc/hosts: %w", err)
	}

	// Set the hostname using hostname command
	if err := hm.setSystemHostname(hostname); err != nil {
		return fmt.Errorf("failed to set system hostname: %w", err)
	}

	hm.logger.Info().
		Str("hostname", hostname).
		Str("fqdn", fqdn).
		Msg("hostname set successfully")

	return nil
}

// GetCurrentHostname returns the current system hostname
func (hm *ResolvConfManager) GetCurrentHostname() (string, error) {
	return os.Hostname()
}

// GetCurrentFQDN returns the current FQDN
func (hm *ResolvConfManager) GetCurrentFQDN() (string, error) {
	hostname, err := hm.GetCurrentHostname()
	if err != nil {
		return "", err
	}

	// Try to get the FQDN from /etc/hosts
	return hm.getFQDNFromHosts(hostname)
}

// updateEtcHostname updates the /etc/hostname file
func (hm *ResolvConfManager) updateEtcHostname(hostname string) error {
	if err := os.WriteFile(hostnamePath, []byte(hostname), 0644); err != nil {
		return fmt.Errorf("failed to write %s: %w", hostnamePath, err)
	}

	hm.logger.Debug().Str("file", hostnamePath).Str("hostname", hostname).Msg("updated /etc/hostname")
	return nil
}

// updateEtcHosts updates the /etc/hosts file
func (hm *ResolvConfManager) updateEtcHosts(hostname, fqdn string) error {
	return hm.updateHostsFile(hostsPath, hostname, fqdn)
}

func hostsLineHasEntry(line, ip, name string) bool {
	if idx := strings.IndexByte(line, '#'); idx >= 0 {
		line = line[:idx]
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != ip {
		return false
	}
	return slices.Contains(fields[1:], name)
}

func isHostAliasLine(line string) bool {
	if idx := strings.IndexByte(line, '#'); idx >= 0 {
		line = line[:idx]
	}
	fields := strings.Fields(line)
	return len(fields) > 0 && fields[0] == "127.0.1.1"
}

func (hm *ResolvConfManager) updateHostsFile(path, hostname, fqdn string) error {
	content, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to read %s: %w", path, err)
	}

	hostLine := fmt.Sprintf("127.0.1.1\t%s %s", hostname, fqdn)
	hostLineExists := false
	hasIPv4Localhost := false
	hasIPv6Localhost := false

	var newLines []string
	trimmed := strings.TrimRight(string(content), "\n")
	if trimmed != "" {
		for _, line := range strings.Split(trimmed, "\n") {
			if isHostAliasLine(line) {
				hostLineExists = true
				line = hostLine
			}
			if hostsLineHasEntry(line, "127.0.0.1", "localhost") {
				hasIPv4Localhost = true
			}
			if hostsLineHasEntry(line, "::1", "localhost") {
				hasIPv6Localhost = true
			}
			newLines = append(newLines, line)
		}
	}

	var prefix []string
	if !hasIPv4Localhost {
		prefix = append(prefix, "127.0.0.1\tlocalhost")
	}
	if !hasIPv6Localhost {
		prefix = append(prefix, "::1\tlocalhost")
	}
	if len(prefix) > 0 {
		newLines = append(prefix, newLines...)
	}

	if !hostLineExists {
		newLines = append(newLines, hostLine)
	}

	output := strings.Join(newLines, "\n") + "\n"

	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, ".hosts-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file for %s: %w", path, err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(0644); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("failed to chmod temp file for %s: %w", path, err)
	}

	if _, err := tmpFile.WriteString(output); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("failed to write temp file for %s: %w", path, err)
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("failed to sync temp file for %s: %w", path, err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close temp file for %s: %w", path, err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("failed to rename temp file to %s: %w", path, err)
	}
	cleanup = false

	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}

	hm.logger.Debug().
		Str("file", path).
		Str("hostname", hostname).
		Str("fqdn", fqdn).
		Msg("updated /etc/hosts")

	return nil
}

// setSystemHostname sets the system hostname using the hostname command
func (hm *ResolvConfManager) setSystemHostname(hostname string) error {
	cmd := exec.Command("hostname", "-F", hostnamePath)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to run hostname command: %w", err)
	}

	hm.logger.Debug().Str("hostname", hostname).Msg("set system hostname")
	return nil
}

// getFQDNFromHosts tries to get the FQDN from /etc/hosts
func (hm *ResolvConfManager) getFQDNFromHosts(hostname string) (string, error) {
	content, err := os.ReadFile(hostsPath)
	if err != nil {
		return hostname, nil // Return hostname as fallback
	}

	lines := strings.Split(string(content), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "127.0.1.1") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				// The second part should be the FQDN
				return parts[1], nil
			}
		}
	}

	return hostname, nil // Return hostname as fallback
}

// ToValidHostname converts a hostname to a valid format
func ToValidHostname(hostname string) string {
	ascii, err := idna.Lookup.ToASCII(hostname)
	if err != nil {
		return ""
	}
	return ascii
}

// ValidateHostname validates a hostname
func ValidateHostname(hostname string) error {
	_, err := idna.Lookup.ToASCII(hostname)
	return err
}
