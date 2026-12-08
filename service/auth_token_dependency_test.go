package service

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

func TestAccessTokenRejectsMalformedJWTClaims(t *testing.T) {
	useTestSessionSecret(t)
	for _, test := range []struct {
		name        string
		change      func(jwt.MapClaims)
		mutateRaw   func(string) string
		expectedErr error
	}{
		{
			name:        "epoch expiry",
			change:      func(claims jwt.MapClaims) { claims["exp"] = 0 },
			expectedErr: ErrAuthTokenExpired,
		},
		{
			name:        "invalid audience type",
			change:      func(claims jwt.MapClaims) { claims["aud"] = 42 },
			expectedErr: ErrAuthTokenInvalid,
		},
		{
			name: "line break inside signature",
			mutateRaw: func(raw string) string {
				position := strings.LastIndexByte(raw, '.') + 3
				return raw[:position] + "\r\n" + raw[position:]
			},
			expectedErr: ErrAuthTokenInvalid,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Now()
			claims := jwt.MapClaims{
				"iss": authTokenIssuer, "aud": authTokenAudience, "sub": "42",
				"exp": now.Add(time.Minute).Unix(), "nbf": now.Add(-time.Second).Unix(),
				"iat": now.Unix(), "jti": "dependency-contract",
				"token_use": accessTokenUse, "sid": "session-1", "uv": 1, "sv": 1,
			}
			if test.change != nil {
				test.change(claims)
			}
			raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(authSigningKey(accessTokenUse))
			require.NoError(t, err)
			if test.mutateRaw != nil {
				raw = test.mutateRaw(raw)
			}
			identity, err := ParseAccessToken(raw)
			require.ErrorIs(t, err, test.expectedErr)
			require.Empty(t, identity)
		})
	}
}
