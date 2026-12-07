//go:build core_upgrade_qa

package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func must(e error) {
	if e != nil {
		panic("isolated fixture operation failed")
	}
}
func main() {
	const dsn = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
	if os.Getenv("SQL_DSN") != dsn {
		panic("only disposable coreupgrade database allowed")
	}
	mode := os.Getenv("QA_RESERVATION_MODE")
	if mode == "" {
		mode = "off"
	}
	if mode != "off" && mode != "observe" && mode != "enforce" {
		panic("invalid isolated reservation mode")
	}
	db, e := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	must(e)
	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	if action := os.Getenv("QA_SEED_ACTION"); action != "" {
		if len(os.Args) != 2 {
			panic("invalid isolated fixture action")
		}
		var err error
		switch action {
		case "admission":
			err = runAdmissionFixture(os.Args[1])
		case "projection-prepare", "projection-runtime":
			err = runProjectionFixture(action, os.Args[1])
		default:
			panic("invalid isolated fixture action")
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "isolated fixture:", err)
			os.Exit(1)
		}
		return
	}
	keys := map[string]any{}
	for i, name := range []string{"hot", "control"} {
		id := 5301 + i
		hash, err := common.Password2Hash("NotForProduction-OnlyLocal!!")
		must(err)
		u := model.User{Id: id, Username: "coreqa_" + name, Password: hash, DisplayName: "Synthetic " + name, Role: 1, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "coreqa_" + name, Quota: 1000000000, QuotaPaid: 1000000000}
		must(db.Create(&u).Error)
		b := make([]byte, 32)
		_, err = rand.Read(b)
		must(err)
		tok := model.Token{Id: 5401 + i, UserId: id, Key: hex.EncodeToString(b), Name: "coreqa_" + name, Status: common.TokenStatusEnabled, CreatedTime: time.Now().Unix(), ExpiredTime: -1, UnlimitedQuota: false, RemainQuota: 1000000000, Group: "default"}
		must(db.Create(&tok).Error)
		keys[name] = map[string]any{"user_id": id, "token_id": tok.Id, "key": "sk-" + tok.Key}
	}
	base := "http://127.0.0.1:56564"
	ch := model.Channel{Id: 5501, Type: 1, Key: "synthetic-mock-no-provider", Name: "coreqa local mock", Status: 1, BaseURL: &base, Models: "gpt-4o-mini", Group: "default"}
	must(db.Create(&ch).Error)
	must(db.Create(&model.Ability{Group: "default", Model: "gpt-4o-mini", ChannelId: 5501, Enabled: true}).Error)
	// Pin only the disposable synthetic fixture. Never depend on future built-in
	// prices or the account's current site settings for an independent oracle.
	for k, v := range map[string]string{
		"quota_setting.trust_quota_usd": "0", "PasswordRegisterEnabled": "false", "quota_setting.output_reserve_mode": mode,
		"ModelRatio": `{"gpt-4o-mini":0.075}`, "CompletionRatio": `{"gpt-4o-mini":4}`,
		"GroupRatio": `{"default":1}`, "GroupGroupRatio": `{}`, "ModelPrice": `{}`,
		"billing_setting.billing_mode": `{"gpt-4o-mini":"ratio"}`,
	} {
		must(db.Exec("INSERT INTO options(key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value", k, v).Error)
	}
	raw, e := common.Marshal(map[string]any{"synthetic_only": true, "base_url": "http://127.0.0.1:56563", "keys": keys, "reservation_mode": mode})
	must(e)
	must(os.WriteFile(os.Args[1], raw, 0600))
	contract, e := common.Marshal(map[string]any{
		"schema": 1, "model": "gpt-4o-mini", "group": "default", "mode": "ratio",
		"prompt_tokens": 128, "completion_tokens": 16, "model_ratio": "0.075",
		"completion_ratio": "4", "group_ratio": "1", "rounding": "positive-half-away-from-zero", "funding": "paid-only",
	})
	must(e)
	must(os.WriteFile(filepath.Join(filepath.Dir(os.Args[1]), "fixture-contract.json"), contract, 0600))
	fmt.Println("Created synthetic accounts, bounded keys and loopback mock only; mode=" + mode)
}
