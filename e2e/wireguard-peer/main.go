package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

type settings struct {
	PrivateKey       string `json:"privateKey"`
	DevicePublicKey  string `json:"devicePublicKey"`
	PresharedKey     string `json:"presharedKey"`
	ListenPort       int    `json:"listenPort"`
	Address          string `json:"address"`
	DeviceAddress    string `json:"deviceAddress"`
	DeviceEndpoint   string `json:"deviceEndpoint"`
	DeviceTargetPort int    `json:"deviceTargetPort"`
	MTU              int    `json:"mtu"`
}

type ready struct {
	Forward    string `json:"forward"`
	ListenPort int    `json:"listenPort"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func hexKey(name, encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != 32 {
		return "", fmt.Errorf("%s is not a WireGuard key", name)
	}
	return hex.EncodeToString(raw), nil
}

func run() error {
	input := json.NewDecoder(os.Stdin)
	var s settings
	if err := input.Decode(&s); err != nil {
		return fmt.Errorf("read settings from standard input: %w", err)
	}
	address, err := netip.ParseAddr(s.Address)
	if err != nil {
		return fmt.Errorf("address: %w", err)
	}
	deviceAddress, err := netip.ParseAddr(s.DeviceAddress)
	if err != nil {
		return fmt.Errorf("deviceAddress: %w", err)
	}

	lines := []string{}
	privateKey, err := hexKey("privateKey", s.PrivateKey)
	if err != nil {
		return err
	}
	lines = append(lines, "private_key="+privateKey, "listen_port="+strconv.Itoa(s.ListenPort))
	devicePublicKey, err := hexKey("devicePublicKey", s.DevicePublicKey)
	if err != nil {
		return err
	}
	lines = append(lines, "public_key="+devicePublicKey)
	if s.PresharedKey != "" {
		presharedKey, err := hexKey("presharedKey", s.PresharedKey)
		if err != nil {
			return err
		}
		lines = append(lines, "preshared_key="+presharedKey)
	}
	lines = append(lines, "allowed_ip="+netip.PrefixFrom(deviceAddress, deviceAddress.BitLen()).String())
	if s.DeviceEndpoint != "" {
		lines = append(lines, "endpoint="+s.DeviceEndpoint)
	}

	tunnel, stack, err := netstack.CreateNetTUN([]netip.Addr{address}, nil, s.MTU)
	if err != nil {
		return fmt.Errorf("create the tunnel: %w", err)
	}
	wireguard := device.NewDevice(tunnel, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "wireguard-peer: "))
	defer wireguard.Close()
	if err := wireguard.IpcSet(strings.Join(lines, "\n") + "\n"); err != nil {
		return fmt.Errorf("configure the tunnel: %w", err)
	}
	if err := wireguard.Up(); err != nil {
		return fmt.Errorf("start the tunnel: %w", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	target := net.JoinHostPort(deviceAddress.String(), strconv.Itoa(s.DeviceTargetPort))
	go func() {
		for {
			local, err := listener.Accept()
			if err != nil {
				return
			}
			go forward(stack, local, target)
		}
	}()

	if err := json.NewEncoder(os.Stdout).Encode(ready{Forward: listener.Addr().String(), ListenPort: s.ListenPort}); err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	return nil
}

func forward(stack *netstack.Net, local net.Conn, target string) {
	defer local.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	remote, err := stack.DialContext(ctx, "tcp", target)
	if err != nil {
		return
	}
	defer remote.Close()
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(remote, local)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(local, remote)
		done <- struct{}{}
	}()
	<-done
}
