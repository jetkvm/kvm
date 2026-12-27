package kvm

import (
	"crypto/tls"
	"crypto/x509"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jetkvm/kvm/internal/timesync"
	"github.com/jetkvm/kvm/internal/websecure"
)

func TestSelfSignedHTTPSAnswersBeforeTheFirstTimeSync(t *testing.T) {
	previousConfig, previousStore, previousSigner, previousSync := config, certStore, certSigner, timeSync
	t.Cleanup(func() {
		config, certStore, certSigner, timeSync = previousConfig, previousStore, previousSigner, previousSync
	})
	defaults := getDefaultConfig()
	config = &defaults
	config.TLSMode = "self-signed"
	timeSync = timesync.NewTimeSync(&timesync.TimeSyncOptions{Logger: timesyncLogger})
	require.False(t, timeSync.IsSyncSuccess())

	storePath := t.TempDir()
	openStore := func() {
		certStore = websecure.NewCertStore(storePath, websecureLogger)
		certStore.LoadCertificates()
		certSigner = websecure.NewSelfSigner(
			certStore,
			websecureLogger,
			webSecureSelfSignedDefaultDomain,
			webSecureSelfSignedOrganization,
			webSecureSelfSignedOU,
			webSecureSelfSignedCAName,
		)
	}
	hello := &tls.ClientHelloInfo{ServerName: "kvm.example.lan"}

	openStore()
	created, err := getCertificate(hello)
	require.NoError(t, err)
	require.NotNil(t, created)
	leaf, err := x509.ParseCertificate(created.Certificate[0])
	require.NoError(t, err)
	assert.Equal(t, []string{"kvm.example.lan"}, leaf.DNSNames)

	openStore()
	served, err := getCertificate(hello)
	require.NoError(t, err)
	require.NotNil(t, served)
	assert.Equal(t, created.Certificate[0], served.Certificate[0])
}
