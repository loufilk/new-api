package service

import (
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func useSupportTicketTestDB(t *testing.T) {
	t.Helper()
	previousDB := model.DB
	previousType := common.MainDatabaseType()
	var driver gorm.Dialector = sqlite.Open("file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared")
	databaseType := common.DatabaseTypeSQLite
	if dsn := os.Getenv("TEST_SERVICE_POSTGRES_DSN"); dsn != "" {
		driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		databaseType = common.DatabaseTypePostgreSQL
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.SupportTicket{}, &model.SupportTicketMessage{}, &model.SupportTicketAttachment{}, &model.SupportTicketSubmission{}, &model.SupportEmailSettings{}, &model.SupportEmailOutbox{}, &model.SupportEmailPreference{}, &model.SupportEmailRate{}))
	model.DB = db
	common.SetMainDatabaseType(databaseType)
	for _, table := range []string{"support_ticket_attachments", "support_ticket_submissions", "support_tickets", "support_ticket_messages", "support_email_settings", "support_email_outboxes", "support_email_preferences", "support_email_rates"} {
		require.NoError(t, db.Exec("DELETE FROM "+table).Error)
	}
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		require.NoError(t, sqlDB.Close())
	})
}

func TestSupportTicketConversationTransitionsAndOwnership(t *testing.T) {
	useSupportTicketTestDB(t)

	created, err := CreateSupportTicket(11, "Cannot use image API", "Please help")
	require.NoError(t, err)
	require.NotNil(t, created.Ticket)
	assert.Equal(t, model.SupportTicketStatusProcessing, created.Ticket.Status)
	assert.True(t, created.Ticket.AdminUnread)
	assert.False(t, created.Ticket.UserUnread)
	require.Len(t, created.Messages, 1)
	assert.Equal(t, model.SupportTicketAuthorUser, created.Messages[0].AuthorRole)

	_, err = GetSupportTicket(12, false, created.Ticket.ID)
	require.ErrorIs(t, err, ErrSupportTicketNotFound)

	userList, err := ListSupportTickets(11, false, "image", "", false, 0, 20)
	require.NoError(t, err)
	require.Len(t, userList.Items, 1)
	assert.Equal(t, int64(1), userList.StatusCounts.Processing)

	ticket, err := ReplySupportTicket(99, true, created.Ticket.ID, "Please send the request ID")
	require.NoError(t, err)
	assert.Equal(t, model.SupportTicketStatusAwaitingUser, ticket.Status)
	assert.True(t, ticket.UserUnread)
	assert.False(t, ticket.AdminUnread)

	unread, err := ListSupportTickets(11, false, "", "", true, 0, 20)
	require.NoError(t, err)
	require.Len(t, unread.Items, 1)
	require.NoError(t, MarkSupportTicketRead(11, false, created.Ticket.ID))
	require.NoError(t, MarkSupportTicketRead(11, false, created.Ticket.ID), "mark-read must be idempotent across database affected-row semantics")
	unread, err = ListSupportTickets(11, false, "", "", true, 0, 20)
	require.NoError(t, err)
	assert.Empty(t, unread.Items)
	require.ErrorIs(t, MarkSupportTicketRead(12, false, created.Ticket.ID), ErrSupportTicketNotFound)

	ticket, err = ReplySupportTicket(11, false, created.Ticket.ID, "Request ID is req_123")
	require.NoError(t, err)
	assert.Equal(t, model.SupportTicketStatusProcessing, ticket.Status)
	assert.True(t, ticket.AdminUnread)

	ticket, err = SetSupportTicketStatus(created.Ticket.ID, model.SupportTicketStatusResolved)
	require.NoError(t, err)
	assert.Equal(t, model.SupportTicketStatusResolved, ticket.Status)
	assert.True(t, ticket.UserUnread)

	_, err = ReplySupportTicket(11, false, created.Ticket.ID, "One more thing")
	require.ErrorIs(t, err, ErrSupportTicketResolved)

	ticket, err = ReplySupportTicket(99, true, created.Ticket.ID, "Reopening with one more question")
	require.NoError(t, err)
	assert.Equal(t, model.SupportTicketStatusAwaitingUser, ticket.Status)

	detail, err := GetSupportTicket(11, false, created.Ticket.ID)
	require.NoError(t, err)
	require.Len(t, detail.Messages, 4)
	assert.Equal(t, []string{
		model.SupportTicketAuthorUser,
		model.SupportTicketAuthorAdmin,
		model.SupportTicketAuthorUser,
		model.SupportTicketAuthorAdmin,
	}, []string{
		detail.Messages[0].AuthorRole,
		detail.Messages[1].AuthorRole,
		detail.Messages[2].AuthorRole,
		detail.Messages[3].AuthorRole,
	})
}

func TestSupportTicketValidationRejectsInvalidInput(t *testing.T) {
	useSupportTicketTestDB(t)

	_, err := CreateSupportTicket(11, "", "message")
	require.ErrorIs(t, err, ErrSupportTicketInvalidInput)
	_, err = CreateSupportTicket(11, strings.Repeat("a", SupportTicketSubjectMaxRunes+1), "message")
	require.ErrorIs(t, err, ErrSupportTicketInvalidInput)
	_, err = CreateSupportTicket(11, "subject", strings.Repeat("a", SupportTicketMessageMaxRunes+1))
	require.ErrorIs(t, err, ErrSupportTicketInvalidInput)
	_, err = ListSupportTickets(11, false, "", "unknown", false, 0, 20)
	require.ErrorIs(t, err, ErrSupportTicketInvalidStatus)
	_, err = SetSupportTicketStatus(1, "unknown")
	require.ErrorIs(t, err, ErrSupportTicketInvalidStatus)
}

func TestSupportWithdrawalClassificationAndLimits(t *testing.T) {
	useSupportTicketTestDB(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.ReferralCommission{}, &model.AgentSimpleAccount{}))
	user := model.User{Username: "support-payout", AffCode: "support-payout", Status: common.UserStatusEnabled, AffQuota: 10_000_000}
	require.NoError(t, db.Create(&user).Error)
	contact := ""
	request := SupportTicketCreateInput{Subject: "My edited subject", Message: "Please check", Category: "withdrawal", ContactEmail: &contact, RequestID: "26a67e09-278f-4d45-90a5-65797fe7d759"}
	held := model.ReferralCommission{UserId: user.Id, SourceUserId: user.Id + 1, ReferenceType: model.ReferralReferenceTopUp, ReferenceId: "hold-test", RewardQuota: 5_000_000, PaidQuota: 100_000_000, Status: model.ReferralCommissionStatusFrozen, MaturesAt: common.GetTimestamp() + 7200}
	require.NoError(t, db.Create(&held).Error)
	_, err := CreateSupportTicketWithOptions(user.Id, request)
	require.ErrorIs(t, err, model.ErrSupportWithdrawalMinimum)
	account := model.AgentSimpleAccount{AgentUserID: user.Id, Status: model.AgentSimpleStatusActive, Version: 1, PaymentAvailableQuota: 6_000_000, PaymentTotalQuota: 6_000_000, CreditLimitQuota: 2_000_000, CreditOutstandingQuota: 2_000_000}
	require.NoError(t, db.Create(&account).Error)
	_, err = CreateSupportTicketWithOptions(user.Id, request)
	require.ErrorIs(t, err, model.ErrSupportWithdrawalMinimum, "pay off debt before counting the minimum")
	require.NoError(t, db.Model(&account).Update("credit_outstanding_quota", 1_000_000).Error)
	opened, err := CreateSupportTicketWithOptions(user.Id, request)
	require.NoError(t, err)
	assert.Equal(t, "withdrawal", opened.Ticket.Category)
	require.NoError(t, db.First(&account, user.Id).Error)
	assert.EqualValues(t, 6_000_000, account.PaymentAvailableQuota)
	assert.EqualValues(t, 1_000_000, account.CreditOutstandingQuota)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 10_000_000, user.AffQuota)
	posted := request
	posted.Category = "withdrawal_recorded"
	_, err = CreateSupportTicketWithOptions(user.Id, posted)
	require.ErrorIs(t, err, ErrSupportTicketInvalidInput)
	_, err = CreateSupportTicketWithOptions(user.Id, SupportTicketCreateInput{Subject: "#withdrawal", Category: "billing", Message: "A normal question", ContactEmail: &contact})
	require.NoError(t, err)
	page, err := ListFilteredSupportTickets(user.Id, model.SupportTicketFilter{AdminView: true, Category: "withdrawal", Status: "processing"}, 0, 5)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, opened.Ticket.ID, page.Items[0].ID)
	assert.EqualValues(t, 1, page.Total)
	other, err := ListFilteredSupportTickets(user.Id+1, model.SupportTicketFilter{Category: "withdrawal"}, 0, 5)
	require.NoError(t, err)
	assert.Empty(t, other.Items)
	require.NoError(t, db.Model(&user).Update("aff_quota", 0).Error)
	replay, err := CreateSupportTicketWithOptions(user.Id, request)
	require.NoError(t, err)
	assert.Equal(t, opened.Ticket.ID, replay.Ticket.ID, "a retry must not become a second application")
}
