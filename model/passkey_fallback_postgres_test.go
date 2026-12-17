package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPasskeyRemovalPreservesLoginPostgres(t *testing.T) {
	for _, tc := range []struct {
		name    string
		methods AccountLoginMethods
		allow   bool
	}{
		{"passkey only", AccountLoginMethods{Passkey: true}, false},
		{"disabled password", AccountLoginMethods{}, false},
		{"enabled password", AccountLoginMethods{Password: true}, true},
		{"disabled provider", AccountLoginMethods{CustomProviderIDs: []int{32}}, false},
		{"enabled provider", AccountLoginMethods{CustomProviderIDs: []int{31}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupGoogleIdentityPostgres(t)
			user := createGoogleIdentityUser(t, "pk-fallback")
			identity := createGoogleIdentitySession(t, user)
			if tc.name != "passkey only" {
				require.NoError(t, DB.Model(user).Update("password", "synthetic-hash").Error)
			}
			require.NoError(t, DB.Create(&UserOAuthBinding{UserId: user.Id, ProviderId: 31, ProviderUserId: "test-subject"}).Error)
			require.NoError(t, DB.Create(&PasskeyCredential{UserID: user.Id, CredentialID: "test-credential", PublicKey: "test-public"}).Error)
			err := DeletePasskeyForSession(identity, tc.methods)
			_, readErr := GetPasskeyByUserID(user.Id)
			var stored User
			require.NoError(t, DB.First(&stored, user.Id).Error)
			if tc.allow {
				require.NoError(t, err)
				require.ErrorIs(t, readErr, ErrPasskeyNotFound)
				require.Equal(t, identity.UserAuthVersion+1, stored.AuthVersion)
			} else {
				require.ErrorIs(t, err, ErrLastLoginMethod)
				require.NoError(t, readErr)
				require.Equal(t, identity.UserAuthVersion, stored.AuthVersion)
			}
		})
	}
}

func TestPasskeyAndOAuthRemovalSerializePostgres(t *testing.T) {
	setupGoogleIdentityPostgres(t)
	user := createGoogleIdentityUser(t, "pk-unlink")
	identity := createGoogleIdentitySession(t, user)
	require.NoError(t, DB.Create(&PasskeyCredential{UserID: user.Id, CredentialID: "test-credential", PublicKey: "test-public"}).Error)
	require.NoError(t, DB.Create(&UserOAuthBinding{UserId: user.Id, ProviderId: 31, ProviderUserId: "test-subject"}).Error)
	methods := AccountLoginMethods{Passkey: true, CustomProviderIDs: []int{31}}
	start, done := make(chan struct{}), make(chan error, 2)
	go func() { <-start; done <- DeletePasskeyForSession(identity, methods) }()
	go func() { <-start; done <- UnbindUserOAuthForSession(identity, 31, methods) }()
	close(start)
	first, second := <-done, <-done
	if first == nil {
		first, second = second, first
	}
	require.NoError(t, second)
	require.True(t, errors.Is(first, ErrLastLoginMethod) || errors.Is(first, ErrUserSessionInactive), "unexpected loser: %v", first)
	var keys, links int64
	require.NoError(t, DB.Model(&PasskeyCredential{}).Where("user_id = ?", user.Id).Count(&keys).Error)
	require.NoError(t, DB.Model(&UserOAuthBinding{}).Where("user_id = ?", user.Id).Count(&links).Error)
	require.EqualValues(t, 1, keys+links)
}
