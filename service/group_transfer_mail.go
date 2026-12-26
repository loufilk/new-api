package service

import (
	"context"
	"fmt"
	"html"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

// The recipient signs in to inspect a current quote. Never include a live
// key, one-click approval link, internal group ID or embedded user input.
func transferEmailContent(id int, language string) (string, string, string) {
	params := map[string]any{"ID": id}
	subject := i18n.Translate(language, i18n.MsgKeyTransferSubject, params)
	plain := i18n.Translate(language, i18n.MsgKeyTransferBody, params)
	return subject, plain, "<p>" + html.EscapeString(plain) + "</p>"
}

func RunGroupTransferEmailWorker(schedule, work context.Context) {
	lifecycle.Periodic(schedule, work, func() time.Duration { return 15 * time.Second }, false, func(ctx context.Context) {
		for range 10 {
			if schedule.Err() != nil || ctx.Err() != nil {
				return
			}
			handled, err := runGroupTransferEmailOnce(ctx)
			if err != nil {
				common.SysError("group transfer email processing failed")
				return
			}
			if !handled {
				return
			}
		}
	})
}

func runGroupTransferEmailOnce(ctx context.Context) (bool, error) {
	row, user, err := model.ClaimGroupTransferMail(ctx, time.Now().Unix())
	if err != nil || row == nil {
		return false, err
	}
	if user == nil {
		return true, nil
	}
	delivery, cancel := context.WithTimeout(ctx, 30*time.Second)
	config, err := readSupportEmailDelivery(delivery)
	sent := false
	if err == nil && config.configured {
		subject, plain, markup := transferEmailContent(row.TokenID, user.GetSetting().Language)
		id := fmt.Sprintf("<group-transfer-%d@notification.invalid>", row.ID)
		if config.provider == "resend" {
			err = common.SendQueuedResend(delivery, config.resendKey, config.resendFrom, subject, user.Email, plain, markup, id)
		} else {
			err = common.SendQueuedSMTP(delivery, config.smtp, subject, user.Email, plain, markup, id)
		}
		sent = err == nil
	}
	cancel()
	finish, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	err = model.FinishGroupTransferMail(finish, row, time.Now().Unix(), sent)
	done()
	return true, err
}
