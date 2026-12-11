package kvm

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/jetkvm/kvm/internal/ota"
)

type releaseServer struct {
	asked chan url.Values
}

func (s *releaseServer) Do(req *http.Request) (*http.Response, error) {
	s.asked <- req.URL.Query()
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"appVersion":"1.0.0","systemVersion":"1.0.0"}`)),
	}, nil
}

func (s *releaseServer) askedToSkipStages(t *testing.T) bool {
	t.Helper()
	select {
	case query := <-s.asked:
		return query.Get("manual") == "true"
	case <-time.After(5 * time.Second):
		t.Fatal("the update server was not asked")
		return false
	}
}

func useReleaseServer(t *testing.T) *releaseServer {
	t.Helper()
	server := &releaseServer{asked: make(chan url.Values, 1)}
	installed := semver.MustParse("1.0.0")
	savedState, savedConfig := otaState, config
	config = &Config{MqttConfig: &MQTTConfig{EnableActions: true}}
	otaState = ota.NewState(ota.Options{
		Logger:            otaLogger,
		SkipConfirmSystem: true,
		GetHTTPClient:     func() ota.HttpClient { return server },
		GetLocalVersion: func() (*semver.Version, *semver.Version, error) {
			return installed, installed, nil
		},
		OnStateUpdate: func(*ota.RPCState) {},
	})
	t.Cleanup(func() { otaState, config = savedState, savedConfig })
	return server
}

func connectedMQTTManager() *MQTTManager {
	m := &MQTTManager{
		client:    &retainingClient{connected: true, retained: map[string]string{}},
		deviceID:  "dev",
		baseTopic: "jetkvm/dev",
	}
	m.connected.Store(true)
	return m
}

func TestUpdateRequestsOfAUserSkipTheRolloutStages(t *testing.T) {
	pinned := updateParams{Components: map[string]string{"app": "1.0.0"}}
	requests := map[string]func() error{
		"check for updates": func() error {
			_, err := rpcGetUpdateStatus()
			return err
		},
		"check for a version": func() error {
			_, err := rpcCheckUpdateComponents(pinned, false)
			return err
		},
		"update": rpcTryUpdate,
		"update to a version": func() error {
			return rpcTryUpdateComponents(pinned, false, false)
		},
		"MQTT install command": func() error {
			connectedMQTTManager().handleUpdateInstallCommand(nil, nil)
			return nil
		},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			server := useReleaseServer(t)
			if err := request(); err != nil {
				t.Fatal(err)
			}
			if !server.askedToSkipStages(t) {
				t.Fatal("the update server was not asked to skip the rollout stages")
			}
		})
	}
}

func TestUpdateRequestsOfTheDeviceFollowTheRolloutStages(t *testing.T) {
	requests := map[string]func() error{
		"auto-update": tryAutoUpdate,
		"MQTT update state": func() error {
			connectedMQTTManager().publishUpdateState()
			return nil
		},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			server := useReleaseServer(t)
			if err := request(); err != nil {
				t.Fatal(err)
			}
			if server.askedToSkipStages(t) {
				t.Fatal("the update server was asked to skip the rollout stages")
			}
		})
	}
}
