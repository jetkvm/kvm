package kvm

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func startAdoptionCode(t *testing.T, a *cloudAdoptionCode) string {
	t.Helper()
	code, err := a.start()
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestCloudAdoptionCodeWorksOnce(t *testing.T) {
	var a cloudAdoptionCode
	code := startAdoptionCode(t, &a)

	if len(code) != 64 {
		t.Fatalf("code has %d characters, want 64 hex characters for 32 random bytes", len(code))
	}
	if !a.consume(code) {
		t.Fatal("the right code was refused")
	}
	if a.consume(code) {
		t.Fatal("the code was accepted a second time")
	}
}

func TestCloudAdoptionCodeRefusesEmptyCode(t *testing.T) {
	var a cloudAdoptionCode
	if a.consume("") {
		t.Fatal("an empty code was accepted with no code stored")
	}
	startAdoptionCode(t, &a)
	if a.consume("") {
		t.Fatal("an empty code was accepted with a code stored")
	}
}

func TestCloudAdoptionCodeWrongCodeKeepsTheValidOne(t *testing.T) {
	var a cloudAdoptionCode
	code := startAdoptionCode(t, &a)

	if a.consume(strings.Repeat("0", len(code))) {
		t.Fatal("a wrong code was accepted")
	}
	if a.consume(code[:len(code)-1]) {
		t.Fatal("a shortened code was accepted")
	}
	if !a.consume(code) {
		t.Fatal("the right code was refused after a wrong one")
	}
}

func TestCloudAdoptionCodeExpires(t *testing.T) {
	var a cloudAdoptionCode
	code := startAdoptionCode(t, &a)

	if remaining := time.Until(a.expires); remaining < 9*time.Minute || remaining > 10*time.Minute {
		t.Fatalf("code expires in %s, want 10 minutes", remaining)
	}

	a.expires = time.Now().Add(-time.Second)
	if a.consume(code) {
		t.Fatal("an expired code was accepted")
	}
}

func TestCloudAdoptionNewCodeReplacesTheOldOne(t *testing.T) {
	var a cloudAdoptionCode
	first := startAdoptionCode(t, &a)
	second := startAdoptionCode(t, &a)

	if first == second {
		t.Fatal("two codes are equal")
	}
	if a.consume(first) {
		t.Fatal("the replaced code was accepted")
	}
	if !a.consume(second) {
		t.Fatal("the new code was refused")
	}
}

func setupCloudRegisterTest(t *testing.T) (register func(body string) *httptest.ResponseRecorder, cloudCalls *atomic.Int32) {
	t.Helper()

	cloudCalls = &atomic.Int32{}
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloudCalls.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(cloud.Close)

	previousConfig := config
	config = &Config{CloudURL: cloud.URL, CloudToken: "existing-token", GoogleIdentity: "existing-identity"}
	cloudAdoption = cloudAdoptionCode{}
	t.Cleanup(func() {
		config = previousConfig
		cloudAdoption = cloudAdoptionCode{}
	})

	router := gin.New()
	router.POST("/cloud/register", handleCloudRegister)
	return func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/cloud/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}, cloudCalls
}

func expectRegistrationUnchanged(t *testing.T, what string) {
	t.Helper()
	if config.CloudToken != "existing-token" || config.GoogleIdentity != "existing-identity" {
		t.Fatalf("%s: stored registration changed to token %q, identity %q", what, config.CloudToken, config.GoogleIdentity)
	}
}

func TestCloudRegisterRefusesRequestWithoutValidState(t *testing.T) {
	register, cloudCalls := setupCloudRegisterTest(t)
	code, err := rpcStartCloudAdoption()
	if err != nil {
		t.Fatal(err)
	}

	for what, body := range map[string]string{
		"no state":    `{"token":"temp","oidcGoogle":"id","clientId":"client"}`,
		"empty state": `{"token":"temp","oidcGoogle":"id","clientId":"client","state":""}`,
		"wrong state": `{"token":"temp","oidcGoogle":"id","clientId":"client","state":"` + strings.Repeat("0", len(code)) + `"}`,
	} {
		rec := register(body)
		expectStatus(t, rec, http.StatusForbidden, what)
		if !strings.Contains(rec.Body.String(), `"error"`) {
			t.Fatalf("%s: body %q has no error field", what, rec.Body.String())
		}
		if calls := cloudCalls.Load(); calls != 0 {
			t.Fatalf("%s: %d requests reached the cloud, want 0", what, calls)
		}
		expectRegistrationUnchanged(t, what)
	}
}

func TestCloudRegisterUsesTheStateOnce(t *testing.T) {
	register, cloudCalls := setupCloudRegisterTest(t)
	code, err := rpcStartCloudAdoption()
	if err != nil {
		t.Fatal(err)
	}
	body := `{"token":"temp","oidcGoogle":"id","clientId":"client","state":"` + code + `"}`

	expectStatus(t, register(body), http.StatusTeapot, "right state")
	if calls := cloudCalls.Load(); calls != 1 {
		t.Fatalf("right state: %d requests reached the cloud, want 1", calls)
	}
	expectRegistrationUnchanged(t, "failed token exchange")

	expectStatus(t, register(body), http.StatusForbidden, "state used a second time")
	if calls := cloudCalls.Load(); calls != 1 {
		t.Fatalf("state used a second time: %d requests reached the cloud, want 1", calls)
	}
}

func TestCloudRegisterKeepsTheRegistrationWhenTheIdentityCheckFails(t *testing.T) {
	register, _ := setupCloudRegisterTest(t)

	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"secretToken":"new-token"}`))
	}))
	t.Cleanup(cloud.Close)
	config.CloudURL = cloud.URL

	var issuer *httptest.Server
	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issuer":"` + issuer.URL + `","authorization_endpoint":"` + issuer.URL + `/auth","token_endpoint":"` + issuer.URL + `/token","jwks_uri":"` + issuer.URL + `/keys","id_token_signing_alg_values_supported":["RS256"]}`))
	}))
	t.Cleanup(issuer.Close)
	previousIssuer := googleOIDCIssuer
	googleOIDCIssuer = issuer.URL
	t.Cleanup(func() { googleOIDCIssuer = previousIssuer })

	code, err := rpcStartCloudAdoption()
	if err != nil {
		t.Fatal(err)
	}

	rec := register(`{"token":"temp","oidcGoogle":"not-a-token","clientId":"client","state":"` + code + `"}`)
	expectStatus(t, rec, http.StatusBadRequest, "failed identity check")
	expectRegistrationUnchanged(t, "failed identity check")
}
