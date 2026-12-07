//go:build funded_lane_qa

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func must(err error) {
	if err != nil {
		panic("funded-lane synthetic seed: " + err.Error())
	}
}

func main() {
	if len(os.Args) != 2 || os.Getenv("QA_FUNDED_SYNTHETIC_FIXTURE") != "1" {
		panic("explicit disposable fixture seed contract required")
	}
	dsn, err := url.Parse(os.Getenv("SQL_DSN"))
	must(err)
	port, err := strconv.Atoi(dsn.Port())
	must(err)
	if dsn.Scheme != "postgres" || dsn.Hostname() != "127.0.0.1" || dsn.Path != "/funded_lanes" ||
		dsn.User.Username() != "funded_bootstrap" || port == 55470 || port >= 56561 && port <= 56570 {
		panic("seed accepts only the newly owned loopback funded_lanes database")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn.String(), PreferSimpleProtocol: true}),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	must(err)
	pool, err := db.DB()
	must(err)
	defer pool.Close()
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(1)
	var systemID, databaseOID string
	must(db.Raw(`SELECT system_identifier::text,(SELECT oid::text FROM pg_database WHERE datname=current_database()) FROM pg_control_system()`).Row().Scan(&systemID, &databaseOID))
	if systemID != os.Getenv("QA_PG_SYSTEM_IDENTIFIER") || databaseOID != os.Getenv("QA_PG_DATABASE_OID") {
		panic("seed PG identity differs from owned process manifest")
	}
	var count int64
	must(db.Model(&model.User{}).Count(&count).Error)
	if count != 0 {
		panic("seed requires an empty fresh application database")
	}
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	must(model.MigrateBillingProjection(ctx, db))
	must(model.MigrateBillingProjectionDelivery(ctx, db))
	keys := map[string]any{}
	for n, name := range []string{"hot", "control"} {
		hash, err := common.Password2Hash("Synthetic-Owned-Fixture-Only!!")
		must(err)
		user := model.User{Id: 5301 + n, Username: "fundedqa_" + name, Password: hash, DisplayName: "Synthetic " + name,
			Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, CacheRevision: 1,
			AffCode: "fundedqa_" + name, Quota: 1000000000, QuotaPaid: 1000000000}
		disabled := false
		user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only", QuotaWarningEnabled: &disabled})
		must(db.Create(&user).Error)
		rawKey := make([]byte, 32)
		_, err = rand.Read(rawKey)
		must(err)
		token := model.Token{Id: 5401 + n, UserId: user.Id, Key: hex.EncodeToString(rawKey), Name: "fundedqa_" + name,
			Status: common.TokenStatusEnabled, CreatedTime: time.Now().Unix(), ExpiredTime: -1, UnlimitedQuota: false,
			RemainQuota: 1000000000, Group: "default", CacheRevision: 1}
		must(db.Create(&token).Error)
		path := "wallet"
		maxTokens := 64
		if name == "hot" {
			path = "funded_lane"
			maxTokens = 16
		}
		keys[name] = map[string]any{"user_id": user.Id, "token_id": token.Id, "key": "sk-" + token.Key,
			"billing_path": path, "max_tokens": maxTokens, "token_fingerprint": model.BillingTokenFingerprint(token.Key), "token_revision": token.CacheRevision,
			"user_auth_version": user.AuthVersion, "user_revision": user.CacheRevision}
	}
	mock := os.Getenv("QA_MOCK_ORIGIN")
	parsed, err := url.Parse(mock)
	must(err)
	if parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" || parsed.Path != "" {
		panic("seed requires the separately owned exact loopback mock origin")
	}
	channel := model.Channel{Id: 5501, Type: 1, Key: "synthetic-funded-lane-provider", Name: "Funded lane owned mock",
		Status: 1, BaseURL: &mock, Models: "gpt-4o-mini", Group: "default"}
	must(db.Create(&channel).Error)
	must(db.Create(&model.Ability{Group: "default", Model: "gpt-4o-mini", ChannelId: 5501, Enabled: true}).Error)
	for key, value := range map[string]string{
		"quota_setting.trust_quota_usd": "0", "PasswordRegisterEnabled": "false", "quota_setting.output_reserve_mode": "enforce",
		"ModelRatio": `{"gpt-4o-mini":0.075}`, "CompletionRatio": `{"gpt-4o-mini":4}`,
		"GroupRatio": `{"default":1}`, "GroupGroupRatio": `{}`, "ModelPrice": `{}`,
		"billing_setting.billing_mode": `{"gpt-4o-mini":"ratio"}`,
	} {
		must(db.Exec(`INSERT INTO options(key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value`, key, value).Error)
	}
	contract := map[string]any{"schema": "funded-lanes-fixture-v1", "synthetic_only": true, "fixture_id": os.Getenv("QA_FIXTURE_ID"),
		"base_url": os.Getenv("QA_GATEWAY_ORIGIN"), "mock_url": mock, "keys": keys, "model": "gpt-4o-mini", "channel_id": 5501,
		"reservation_mode": "enforce", "pg_identity": map[string]any{"system_identifier": systemID, "database_oid": databaseOID},
		"pricing": map[string]any{"prompt_tokens": 128, "completion_tokens": 16, "actual_quota": 14, "model_ratio": "0.075",
			"completion_ratio": "4", "group_ratio": "1", "rounding": "positive-half-away-from-zero"}}
	raw, err := common.Marshal(contract)
	must(err)
	file, err := os.OpenFile(os.Args[1], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	_, err = file.Write(raw)
	must(errors.Join(err, file.Close()))
	fmt.Println("Created two original synthetic wallets/Keys, exact-price Chat fixture and empty analytical tables")
}
