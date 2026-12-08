package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmailIdentityExactNormalizedAndAmbiguous(t *testing.T) {
	setupUserUpdateTestState(t)
	stored := User{Username: "email-identity", Email: "Owner+tag@Example.invalid", Status: common.UserStatusEnabled, AffCode: "emailidentity"}
	require.NoError(t, DB.Create(&stored).Error)
	matched, err := GetUniqueUserByEmail(" OWNER+tag@example.INVALID ")
	require.NoError(t, err)
	assert.Equal(t, stored.Id, matched.Id)
	_, err = GetUniqueUserByEmail("ówner+tag@example.invalid")
	assert.ErrorIs(t, err, ErrEmailNotFound)
	missing := User{Email: "missing@example.invalid"}
	assert.ErrorIs(t, missing.FillUserByEmail(), ErrEmailNotFound)
	matchedUser := User{Email: "OWNER+tag@example.invalid"}
	require.NoError(t, matchedUser.FillUserByEmail())
	assert.Equal(t, stored.Id, matchedUser.Id)
	duplicate := User{Username: "email-duplicate", Email: "owner+tag@example.invalid", Status: common.UserStatusEnabled, AffCode: "emailduplicate"}
	require.NoError(t, DB.Create(&duplicate).Error)
	_, err = GetUniqueUserByEmail("owner+tag@example.invalid")
	assert.ErrorIs(t, err, ErrEmailAmbiguous)
}

func TestEmailLoginKeepsUsernamePrecedenceAndNormalizesAddress(t *testing.T) {
	setupUserUpdateTestState(t)
	password, err := common.HashAccountPassword("Email-identity-password-123")
	require.NoError(t, err)
	owner := User{Username: "email-owner", Email: "Owner@Example.invalid", Password: password, Status: common.UserStatusEnabled, AffCode: "emaillogin"}
	require.NoError(t, DB.Create(&owner).Error)
	login := User{Username: " OWNER@example.invalid ", Password: "Email-identity-password-123"}
	require.NoError(t, login.ValidateAndFill())
	assert.Equal(t, owner.Id, login.Id)
	usernameOwner := User{Username: "owner@example.invalid", Email: "different@example.invalid", Password: password, Status: common.UserStatusEnabled, AffCode: "usernamefirst"}
	require.NoError(t, DB.Create(&usernameOwner).Error)
	login = User{Username: "owner@example.invalid", Password: "Email-identity-password-123"}
	require.NoError(t, login.ValidateAndFill())
	assert.Equal(t, usernameOwner.Id, login.Id)
}
