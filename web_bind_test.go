package kvm

import (
	"context"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/guregu/null/v6"
	"github.com/jetkvm/kvm/internal/network/types"
)

func TestGetBindAddresses(t *testing.T) {
	origConfig := config
	t.Cleanup(func() { config = origConfig })

	tests := []struct {
		name         string
		loopbackOnly bool
		ipv4Mode     string
		ipv6Mode     string
		port         int
		want         []string
	}{
		{
			name:         "loopback both IPv4 and IPv6 uses literal loopback addresses",
			loopbackOnly: true,
			ipv4Mode:     "dhcp",
			ipv6Mode:     "slaac",
			port:         80,
			want:         []string{"127.0.0.1:80", "[::1]:80"},
		},
		{
			name:         "loopback IPv4 only",
			loopbackOnly: true,
			ipv4Mode:     "dhcp",
			ipv6Mode:     "disabled",
			port:         80,
			want:         []string{"127.0.0.1:80"},
		},
		{
			name:         "loopback IPv6 only",
			loopbackOnly: true,
			ipv4Mode:     "disabled",
			ipv6Mode:     "slaac",
			port:         443,
			want:         []string{"[::1]:443"},
		},
		{
			name:         "all interfaces both IPv4 and IPv6",
			loopbackOnly: false,
			ipv4Mode:     "dhcp",
			ipv6Mode:     "slaac",
			port:         80,
			want:         []string{":80"},
		},
		{
			name:         "all interfaces IPv4 only",
			loopbackOnly: false,
			ipv4Mode:     "dhcp",
			ipv6Mode:     "disabled",
			port:         80,
			want:         []string{"0.0.0.0:80"},
		},
		{
			name:         "all interfaces IPv6 only",
			loopbackOnly: false,
			ipv4Mode:     "disabled",
			ipv6Mode:     "slaac",
			port:         443,
			want:         []string{"[::]:443"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			config = &Config{
				LocalLoopbackOnly: tc.loopbackOnly,
				NetworkConfig: &types.NetworkConfig{
					IPv4Mode: null.StringFrom(tc.ipv4Mode),
					IPv6Mode: null.StringFrom(tc.ipv6Mode),
				},
			}

			got := getBindAddresses(tc.port)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("getBindAddresses(%d) = %v, want %v", tc.port, got, tc.want)
			}

			if tc.loopbackOnly {
				for _, addr := range got {
					host, _, err := net.SplitHostPort(addr)
					if err != nil {
						t.Fatalf("invalid host:port %q: %v", addr, err)
					}
					ip := net.ParseIP(host)
					if ip == nil || !ip.IsLoopback() {
						t.Fatalf("expected literal loopback IP in %q, got host %q", addr, host)
					}
				}
			}
		})
	}
}

func TestListenOnAddressesAndServeListeners(t *testing.T) {
	t.Run("succeeds when at least one address binds", func(t *testing.T) {
		listeners, err := listenOnAddresses([]string{"127.0.0.1:0", "invalid:addr:port"}, nil)
		if err != nil {
			t.Fatalf("expected partial bind to succeed, got error: %v", err)
		}
		defer func() {
			for _, ln := range listeners {
				_ = ln.Close()
			}
		}()

		if len(listeners) != 1 {
			t.Fatalf("expected 1 listener, got %d", len(listeners))
		}
	})

	t.Run("returns error when no addresses bind", func(t *testing.T) {
		if _, err := listenOnAddresses([]string{"invalid:addr:port"}, nil); err == nil {
			t.Fatal("expected error when all bind addresses fail")
		}
		if _, err := listenOnAddresses(nil, nil); err == nil {
			t.Fatal("expected error when no bind addresses are provided")
		}
	})

	t.Run("serves and shuts down across multiple listeners", func(t *testing.T) {
		listeners, err := listenOnAddresses([]string{"127.0.0.1:0", "127.0.0.1:0"}, nil)
		if err != nil {
			t.Fatalf("listenOnAddresses failed: %v", err)
		}

		srv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}),
			ReadHeaderTimeout: time.Second,
		}

		serveDone := make(chan error, 1)
		go func() {
			serveDone <- serveListeners(srv, listeners, false)
		}()

		for _, ln := range listeners {
			resp, err := http.Get("http://" + ln.Addr().String())
			if err != nil {
				t.Fatalf("GET %s failed: %v", ln.Addr().String(), err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", ln.Addr().String(), resp.StatusCode)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown failed: %v", err)
		}
		if err := <-serveDone; err != nil {
			t.Fatalf("serveListeners returned error after Shutdown: %v", err)
		}
	})
}
