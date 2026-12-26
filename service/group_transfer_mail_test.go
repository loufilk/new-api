package service

import (
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupTransferEmailPostgresRetryAndPrivacy(t *testing.T) {
	require.NoError(t, i18n.Init())
	fixture := newSupportSMTPFixture(t, 1, false)
	recipient := setupSupportEmailService(t, fixture)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.GroupKeyTransfer{}))
	require.NoError(t, db.Where("1=1").Delete(&model.GroupKeyTransfer{}).Error)
	const secret = "synthetic-never-include-in-email"
	token := model.Token{Key: secret, UserId: recipient.Id, Group: "secret-route", Status: common.TokenStatusDisabled}
	require.NoError(t, db.Create(&token).Error)
	t.Cleanup(func() {
		db.Unscoped().Delete(&token)
		db.Where("user_id = ?", recipient.Id).Delete(&model.GroupKeyTransfer{})
	})
	row := model.GroupKeyTransfer{TokenID: token.Id, UserID: recipient.Id, State: model.TransferPending, MailStatus: "queued", NextMailAt: time.Now().Unix()}
	require.NoError(t, db.Create(&row).Error)
	require.NoError(t, db.Model(&token).Update("pending_transfer_id", row.ID).Error)
	ctx := t.Context()
	for _, status := range []string{"queued", "sent"} {
		done, err := runGroupTransferEmailOnce(ctx)
		require.NoError(t, err)
		require.True(t, done)
		require.NoError(t, db.First(&row, row.ID).Error)
		require.Equal(t, status, row.MailStatus)
		if status == "queued" {
			require.Greater(t, row.NextMailAt, time.Now().Unix())
			require.NoError(t, db.Model(&row).Update("next_mail_at", 0).Error)
		}
	}
	require.Len(t, fixture.messages, 2)
	first, second := <-fixture.messages, <-fixture.messages
	require.NotEmpty(t, supportMessageID(first.Data))
	assert.Equal(t, supportMessageID(first.Data), supportMessageID(second.Data))
	assert.Contains(t, first.Recipient, "customer@example.invalid")
	assert.NotContains(t, first.Data, secret)
	_, plain, markup := transferEmailContent(token.Id, "en")
	assert.Contains(t, plain, "paused")
	assert.False(t, strings.Contains(markup, "secret-route"))
	done, err := runGroupTransferEmailOnce(ctx)
	require.NoError(t, err)
	assert.False(t, done)
}
