package identity

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCertificateEncoding(t *testing.T) {
	host := hostKey(t, "host-1")

	cert, err := IssueCertificate([]byte(testSeed), PublicKey(host), CertificateSpec{
		Network: "net", Hostname: "host-1",
	})
	require.NoError(t, err)

	parts := strings.Split(cert, ".")
	require.Len(t, parts, 3)

	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)
	assert.Equal(t, `{"alg":"ML-DSA-44","typ":"JWT"}`, string(header))

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	assert.Equal(t, `{"iss":"upgradoor-signer","net":"net","sub":"host-1",`+
		`"cnf":{"jwk":{"kty":"AKP","alg":"ML-DSA-44","pub":"`+EncodePublicKey(PublicKey(host))+`"}}}`,
		string(payload))
}

func TestCertificateGroup(t *testing.T) {
	host := PublicKey(hostKey(t, "host-1"))

	signer, err := DeriveSignerKey([]byte(testSeed))
	require.NoError(t, err)

	for _, group := range []string{"", "snapshotter-mainnet"} {
		raw, signErr := SignCertificate(signer, host, CertificateSpec{
			Network: "net", Hostname: "host-1", Group: group,
		})
		require.NoError(t, signErr)

		cert, verifyErr := VerifyCertificate(PublicKey(signer), "net", raw)
		require.NoError(t, verifyErr)
		assert.Equal(t, group, cert.Group)

		info, readErr := ReadCertificate(strings.NewReader(raw), EncodePublicKey(PublicKey(signer)), "net")
		require.NoError(t, readErr)
		assert.Equal(t, group, info.Group)
	}

	_, err = SignCertificate(signer, host, CertificateSpec{
		Network: "net", Hostname: "host-1", Group: "a/b",
	})
	require.ErrorIs(t, err, ErrInvalidName)

	// A signed certificate with an invalid group is still rejected.
	forged, err := signCompact(signer, certHeader, []byte(`{"iss":"upgradoor-signer","net":"net",`+
		`"sub":"host-1","grp":"a/b","cnf":{"jwk":{"kty":"AKP","alg":"ML-DSA-44","pub":"`+
		EncodePublicKey(host)+`"}}}`))
	require.NoError(t, err)

	_, err = VerifyCertificate(PublicKey(signer), "net", forged)
	require.ErrorIs(t, err, ErrBadCertificate)
}
