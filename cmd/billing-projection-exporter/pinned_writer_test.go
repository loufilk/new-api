package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParsePinnedWriterTrustSource(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	makePEM := func(ca bool) []byte {
		t.Helper()
		cert := &x509.Certificate{
			SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
			IsCA: ca, BasicConstraintsValid: true,
		}
		if ca {
			cert.KeyUsage = x509.KeyUsageCertSign
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, private)
		require.NoError(t, err)
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	validCA := makePEM(true)
	pin := strings.Repeat("ab", 32)
	trust, err := parsePinnedWriterTrust(validCA, pin)
	require.NoError(t, err)
	require.NotNil(t, trust.Roots)
	require.EqualValues(t, 0xab, trust.LeafSHA256[0])

	for _, tc := range []struct {
		name string
		pem  []byte
		pin  string
	}{
		{"empty", nil, pin},
		{"oversized", make([]byte, pinnedWriterMaxCABytes+1), pin},
		{"not-ca", makePEM(false), pin},
		{"leading-junk", append([]byte("junk\n"), validCA...), pin},
		{"trailing-junk", append(append([]byte(nil), validCA...), []byte("junk\n")...), pin},
		{"nested-block", append([]byte("-----BEGIN CERTIFICATE-----\ninvalid\n"), validCA...), pin},
		{"invalid-pin", validCA, strings.Repeat("xx", 32)},
		{"upper-pin", validCA, strings.ToUpper(pin)},
		{"zero-pin", validCA, strings.Repeat("0", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePinnedWriterTrust(tc.pem, tc.pin)
			require.ErrorIs(t, err, errPinnedWriterTrust)
			require.Nil(t, got)
		})
	}
}
