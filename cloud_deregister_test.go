package kvm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDeregisterClearsTheRegistrationWhateverTheCloudAnswers(t *testing.T) {
	type cloudRequest struct {
		method, path, authorization string
	}

	cases := map[string]struct {
		status      int
		unreachable bool
	}{
		"cloud removes the device":       {status: http.StatusOK},
		"cloud does not know the device": {status: http.StatusNotFound},
		"cloud refuses the token":        {status: http.StatusUnauthorized},
		"cloud fails":                    {status: http.StatusInternalServerError},
		"cloud is unreachable":           {unreachable: true},
	}

	for what, c := range cases {
		t.Run(what, func(t *testing.T) {
			requests := make(chan cloudRequest, 1)
			cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- cloudRequest{r.Method, r.URL.Path, r.Header.Get("Authorization")}
				w.WriteHeader(c.status)
			}))
			t.Cleanup(cloud.Close)
			if c.unreachable {
				cloud.Close()
			}

			previousConfig, previousPath := config, configPath
			cloudConnectionStateLock.Lock()
			previousState := cloudConnectionState
			cloudConnectionState = CloudConnectionStateConnected
			cloudConnectionStateLock.Unlock()
			t.Cleanup(func() {
				config, configPath = previousConfig, previousPath
				cloudConnectionStateLock.Lock()
				cloudConnectionState = previousState
				cloudConnectionStateLock.Unlock()
			})
			config = &Config{CloudURL: cloud.URL, CloudToken: "existing-token", GoogleIdentity: "existing-identity", CloudOIDCIssuer: "https://existing-issuer.example"}
			configPath = filepath.Join(t.TempDir(), "kvm_config.json")

			if err := rpcDeregisterDevice(); err != nil {
				t.Fatalf("deregister failed: %v", err)
			}

			if !c.unreachable {
				got := <-requests
				want := cloudRequest{http.MethodDelete, "/devices/" + GetDeviceID(), "Bearer existing-token"}
				if got != want {
					t.Fatalf("cloud got %+v, want %+v", got, want)
				}
			}

			data, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			var saved Config
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
			if saved.CloudToken != "" || saved.GoogleIdentity != "" || saved.CloudOIDCIssuer != "" {
				t.Fatalf("saved registration is token %q, identity %q, issuer %q, want all empty", saved.CloudToken, saved.GoogleIdentity, saved.CloudOIDCIssuer)
			}
			if saved.CloudURL != cloud.URL {
				t.Fatalf("saved cloud URL is %q, want %q", saved.CloudURL, cloud.URL)
			}

			cloudConnectionStateLock.Lock()
			state := cloudConnectionState
			cloudConnectionStateLock.Unlock()
			if state != CloudConnectionStateNotConfigured {
				t.Fatalf("cloud connection state is %v, want not configured", state)
			}
		})
	}
}
