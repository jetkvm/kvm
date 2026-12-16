package kvm

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	previousConfig, previousPath := config, configPath
	config = &Config{CloudURL: cloud.URL, CloudToken: "existing-token", GoogleIdentity: "existing-identity"}
	configPath = filepath.Join(t.TempDir(), "kvm_config.json")
	cloudAdoption = cloudAdoptionCode{}
	t.Cleanup(func() {
		config, configPath = previousConfig, previousPath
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
		"no state":    `{"token":"temp","oidcGoogle":"id"}`,
		"empty state": `{"token":"temp","oidcGoogle":"id","state":""}`,
		"wrong state": `{"token":"temp","oidcGoogle":"id","state":"` + strings.Repeat("0", len(code)) + `"}`,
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
	body := `{"token":"temp","oidcGoogle":"id","state":"` + code + `"}`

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

func cloudAnswersTokenExchange(t *testing.T, answer string) {
	t.Helper()
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(cloud.Close)
	config.CloudURL = cloud.URL
}

type fakeGoogle struct {
	url string
	key *rsa.PrivateKey
}

func startFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	google := &fakeGoogle{key: key}
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/keys" {
			_ = json.NewEncoder(w).Encode(gin.H{"keys": []gin.H{{
				"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "test-key",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}}})
			return
		}
		_ = json.NewEncoder(w).Encode(gin.H{
			"issuer":                                google.url,
			"authorization_endpoint":                google.url + "/auth",
			"token_endpoint":                        google.url + "/token",
			"jwks_uri":                              google.url + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	}))
	t.Cleanup(issuer.Close)
	google.url = issuer.URL

	previousIssuer := googleOIDCIssuer
	googleOIDCIssuer = issuer.URL
	t.Cleanup(func() { googleOIDCIssuer = previousIssuer })
	return google
}

func (g *fakeGoogle) idToken(t *testing.T, audience, subject string) string {
	t.Helper()
	encode := func(v gin.H) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	now := time.Now().Unix()
	signed := encode(gin.H{"alg": "RS256", "kid": "test-key", "typ": "JWT"}) + "." +
		encode(gin.H{"iss": g.url, "aud": audience, "sub": subject, "iat": now, "exp": now + 3600})
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, g.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func startAdoption(t *testing.T) string {
	t.Helper()
	code, err := rpcStartCloudAdoption()
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestCloudRegisterKeepsTheRegistrationWhenTheIdentityCheckFails(t *testing.T) {
	register, _ := setupCloudRegisterTest(t)
	cloudAnswersTokenExchange(t, `{"secretToken":"new-token","googleClientId":"cloud-client"}`)
	startFakeGoogle(t)

	rec := register(`{"token":"temp","oidcGoogle":"not-a-token","state":"` + startAdoption(t) + `"}`)
	expectStatus(t, rec, http.StatusBadRequest, "failed identity check")
	expectRegistrationUnchanged(t, "failed identity check")
}

func TestCloudRegisterRefusesALoginForAnotherClientID(t *testing.T) {
	register, _ := setupCloudRegisterTest(t)
	cloudAnswersTokenExchange(t, `{"secretToken":"new-token","googleClientId":"cloud-client"}`)
	login := startFakeGoogle(t).idToken(t, "other-client", "user-1")

	rec := register(`{"token":"temp","oidcGoogle":"` + login + `","clientId":"other-client","state":"` + startAdoption(t) + `"}`)
	expectStatus(t, rec, http.StatusBadRequest, "login for another client ID")
	expectRegistrationUnchanged(t, "login for another client ID")
}

func TestCloudRegisterRefusesACloudThatSendsNoClientID(t *testing.T) {
	register, _ := setupCloudRegisterTest(t)
	cloudAnswersTokenExchange(t, `{"secretToken":"new-token"}`)
	login := startFakeGoogle(t).idToken(t, "cloud-client", "user-1")

	rec := register(`{"token":"temp","oidcGoogle":"` + login + `","clientId":"cloud-client","state":"` + startAdoption(t) + `"}`)
	expectStatus(t, rec, http.StatusInternalServerError, "cloud answer without a client ID")
	if !strings.Contains(rec.Body.String(), "Google client ID") {
		t.Fatalf("body %q does not name the missing client ID", rec.Body.String())
	}
	expectRegistrationUnchanged(t, "cloud answer without a client ID")
}

func TestCloudRegisterStoresTheLoginForTheCloudsClientID(t *testing.T) {
	register, _ := setupCloudRegisterTest(t)
	cloudAnswersTokenExchange(t, `{"secretToken":"new-token","googleClientId":"cloud-client"}`)
	login := startFakeGoogle(t).idToken(t, "cloud-client", "user-1")

	rec := register(`{"token":"temp","oidcGoogle":"` + login + `","state":"` + startAdoption(t) + `"}`)
	expectStatus(t, rec, http.StatusOK, "login for the cloud's client ID")

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved Config
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.CloudToken != "new-token" || saved.GoogleIdentity != "cloud-client:user-1" {
		t.Fatalf("saved registration is token %q, identity %q, want new-token and cloud-client:user-1", saved.CloudToken, saved.GoogleIdentity)
	}
}

func TestCloudRegisterCannotActivateALoginDuringReset(t *testing.T) {
	register, _ := setupCloudRegisterTest(t)
	cloudAnswersTokenExchange(t, `{"secretToken":"new-token","googleClientId":"cloud-client"}`)
	login := startFakeGoogle(t).idToken(t, "cloud-client", "user-1")
	code := startAdoption(t)
	if err := blockConfigWritesForReset(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { factoryResetting.Store(false) })

	rec := register(`{"token":"temp","oidcGoogle":"` + login + `","state":"` + code + `"}`)
	expectStatus(t, rec, http.StatusConflict, "registration during reset")
	expectRegistrationUnchanged(t, "registration during reset")
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("expected no config file after reset, stat returned %v", err)
	}
}
