package netbird

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

const (
	InterfaceName        = "wt0"
	DefaultManagementURL = "https://api.netbird.io"
)

type State string

const (
	StateStopped    State = "stopped"
	StateConnecting State = "connecting"
	StateNeedsLogin State = "needs-login"
	StateConnected  State = "connected"
)

type Status struct {
	HasStoredState bool       `json:"hasStoredState,omitempty"`
	Enabled        bool       `json:"enabled"`
	State          State      `json:"state"`
	ManagementURL  string     `json:"managementURL"`
	LoginURL       string     `json:"loginURL,omitempty"`
	LoginCode      string     `json:"loginCode,omitempty"`
	LoginEndsAt    *time.Time `json:"loginEndsAt,omitempty"`
	DNSName        string     `json:"dnsName,omitempty"`
	IPv4           string     `json:"ipv4,omitempty"`
	IPv6           string     `json:"ipv6,omitempty"`
	Error          string     `json:"error,omitempty"`
}

func EffectiveManagementURL(managementURL string) string {
	if managementURL == "" {
		return DefaultManagementURL
	}
	return managementURL
}

func NormalizeManagementURL(managementURL string) (string, error) {
	trimmed := strings.TrimSpace(managementURL)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid server URL: %w", err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New("the server URL must start with http:// or https://")
	}
	if parsed.Hostname() == "" {
		return "", errors.New("the server URL must include a host")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || strings.Trim(parsed.Path, "/") != "" {
		return "", errors.New("the server URL can have only a host and a port")
	}
	normalized := (&url.URL{Scheme: parsed.Scheme, Host: strings.ToLower(parsed.Host)}).String()
	if normalized == DefaultManagementURL || normalized == DefaultManagementURL+":443" {
		return "", nil
	}
	return normalized, nil
}

func serverAddress(managementURL string) (address string, secure bool, err error) {
	parsed, err := url.Parse(EffectiveManagementURL(managementURL))
	if err != nil {
		return "", false, err
	}
	secure = parsed.Scheme == "https"
	port := parsed.Port()
	if port == "" {
		port = "80"
		if secure {
			port = "443"
		}
	}
	return net.JoinHostPort(parsed.Hostname(), port), secure, nil
}
