package kvm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	useOTAState(t, server, func(*ota.RPCState) {})
	return server
}

func useOTAState(t *testing.T, server ota.HttpClient, onStateUpdate ota.OnStateUpdateFunc) {
	t.Helper()
	installed := semver.MustParse("1.0.0")
	savedState, savedConfig, savedLatest := otaState, config, lastKnownLatestVersion
	config = &Config{MqttConfig: &MQTTConfig{EnableActions: true}}
	lastKnownLatestVersion = ""
	otaState = ota.NewState(ota.Options{
		Logger:            otaLogger,
		SkipConfirmSystem: true,
		GetHTTPClient:     func() ota.HttpClient { return server },
		GetLocalVersion: func() (*semver.Version, *semver.Version, error) {
			return installed, installed, nil
		},
		OnStateUpdate: onStateUpdate,
	})
	t.Cleanup(func() {
		otaState, config, lastKnownLatestVersion = savedState, savedConfig, savedLatest
	})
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

func publishedUpdateState(t *testing.T, m *MQTTManager) mqttUpdateState {
	t.Helper()
	m.publishUpdateState()
	var state mqttUpdateState
	retained := m.client.(*retainingClient).retained["jetkvm/dev/update/state"]
	if err := json.Unmarshal([]byte(retained), &state); err != nil {
		t.Fatal(err)
	}
	return state
}

type stagedReleaseServer struct {
	signatureAsked chan struct{}
	failSignature  chan struct{}
}

func (s *stagedReleaseServer) Do(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, ".sig") {
		s.signatureAsked <- struct{}{}
		<-s.failSignature
		return nil, errors.New("stopped by the test")
	}
	release := `{"appVersion":"1.0.0","systemVersion":"1.0.0"}`
	if req.URL.Query().Get("manual") == "true" {
		release = `{"appVersion":"2.0.0","appUrl":"http://update.test/app","appSigUrl":"http://update.test/app.sig","systemVersion":"1.0.0"}`
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(release)),
	}, nil
}

func TestMQTTUpdateStateNamesTheVersionThatAUserInstalls(t *testing.T) {
	server := &stagedReleaseServer{
		signatureAsked: make(chan struct{}),
		failSignature:  make(chan struct{}),
	}
	ended := make(chan struct{}, 8)
	useOTAState(t, server, func(state *ota.RPCState) {
		if !state.Updating {
			ended <- struct{}{}
		}
	})
	m := connectedMQTTManager()

	if state := publishedUpdateState(t, m); state.InProgress || state.LatestVersion == "2.0.0" {
		t.Fatalf("outside the rollout stage the MQTT update state is %+v", state)
	}

	if err := rpcTryUpdate(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-server.signatureAsked:
	case <-time.After(5 * time.Second):
		t.Fatal("the update did not start")
	}
	state := publishedUpdateState(t, m)
	close(server.failSignature)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the update did not end")
	}
	if !state.InProgress || state.LatestVersion != "2.0.0" {
		t.Fatalf("during the update of 2.0.0 the MQTT update state is %+v", state)
	}
}

type heldReleaseServer struct {
	asked    chan struct{}
	versions chan string
}

func (s *heldReleaseServer) Do(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, ".sig") {
		return nil, errors.New("stopped by the test")
	}
	s.asked <- struct{}{}
	release := fmt.Sprintf(
		`{"appVersion":%q,"appUrl":"http://update.test/app","appSigUrl":"http://update.test/app.sig","systemVersion":"1.0.0"}`,
		<-s.versions,
	)
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(release)),
	}, nil
}

func TestMQTTUpdateStateDoesNotNameTheVersionOfAnEarlierUpdate(t *testing.T) {
	server := &heldReleaseServer{
		asked:    make(chan struct{}, 2),
		versions: make(chan string, 1),
	}
	useOTAState(t, server, func(*ota.RPCState) {})
	m := connectedMQTTManager()

	server.versions <- "3.0.0"
	if err := otaState.TryUpdate(context.Background(), ota.UpdateParams{}); err == nil {
		t.Fatal("the update of 3.0.0 did not fail")
	}
	<-server.asked

	ended := make(chan struct{})
	go func() {
		_ = otaState.TryUpdate(context.Background(), ota.UpdateParams{})
		close(ended)
	}()
	select {
	case <-server.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the second update did not ask the update server")
	}
	state := publishedUpdateState(t, m)
	server.versions <- "2.0.0"
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the second update did not end")
	}
	if !state.InProgress || state.LatestVersion == "3.0.0" {
		t.Fatalf("before the second update has its release, the MQTT update state is %+v", state)
	}
}
