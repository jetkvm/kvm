package videosend

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"sync"

	"github.com/pion/dtls/v3"
	"github.com/pion/dtls/v3/pkg/crypto/prf"
	"github.com/pion/dtls/v3/pkg/protocol/handshake"
)

const (
	srtpKeySize  = 16
	srtpSaltSize = 14
	srtpAuthSize = 20
)

type srtpKeys struct {
	key  [srtpKeySize]byte
	salt [srtpSaltSize]byte
	auth [srtpAuthSize]byte
}

type keyExporter struct {
	onKeys func(*srtpKeys)

	mu           sync.Mutex
	serverRandom [handshake.RandomLength]byte
	hash         func() hash.Hash
}

func (e *keyExporter) serverHello(hello handshake.MessageServerHello) handshake.Message {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.serverRandom = hello.Random.MarshalFixed()
	e.hash = sha256.New
	if hello.CipherSuiteID != nil {
		switch dtls.CipherSuiteID(*hello.CipherSuiteID) {
		case dtls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, dtls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384:
			e.hash = sha512.New384
		}
	}
	return &hello
}

func (e *keyExporter) Write(line []byte) (int, error) {
	var clientRandomHex, masterSecretHex string
	if _, err := fmt.Sscanf(string(line), "CLIENT_RANDOM %s %s", &clientRandomHex, &masterSecretHex); err != nil {
		return len(line), nil
	}
	clientRandom, err := hex.DecodeString(clientRandomHex)
	if err != nil {
		return 0, err
	}
	masterSecret, err := hex.DecodeString(masterSecretHex)
	if err != nil {
		return 0, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.hash == nil {
		return len(line), nil
	}
	keys, err := exportServerKeys(masterSecret, clientRandom, e.serverRandom[:], e.hash)
	if err != nil {
		return 0, err
	}
	e.onKeys(keys)
	return len(line), nil
}

func exportServerKeys(masterSecret, clientRandom, serverRandom []byte, h func() hash.Hash) (*srtpKeys, error) {
	seed := append(append([]byte("EXTRACTOR-dtls_srtp"), clientRandom...), serverRandom...)
	material, err := prf.PHash(masterSecret, seed, 2*(srtpKeySize+srtpSaltSize), h)
	if err != nil {
		return nil, err
	}
	return deriveSRTPKeys(material[srtpKeySize:][:srtpKeySize], material[2*srtpKeySize+srtpSaltSize:][:srtpSaltSize])
}

func deriveSRTPKeys(masterKey, masterSalt []byte) (*srtpKeys, error) {
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	derive := func(label byte, out []byte) {
		var iv [aes.BlockSize]byte
		copy(iv[:], masterSalt)
		iv[7] ^= label
		cipher.NewCTR(block, iv[:]).XORKeyStream(out, out)
	}
	keys := &srtpKeys{}
	derive(0, keys.key[:])
	derive(1, keys.auth[:])
	derive(2, keys.salt[:])
	return keys, nil
}
