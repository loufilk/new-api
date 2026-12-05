//go:build ignore

package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"os"
	"time"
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
	for k, v := range map[string]string{"quota_setting.trust_quota_usd": "0", "PasswordRegisterEnabled": "false", "quota_setting.output_reserve_mode": mode} {
		must(db.Exec("INSERT INTO options(key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value", k, v).Error)
	}
	raw, e := common.Marshal(map[string]any{"synthetic_only": true, "base_url": "http://127.0.0.1:56563", "keys": keys, "reservation_mode": mode})
	must(e)
	must(os.WriteFile(os.Args[1], raw, 0600))
	fmt.Println("Created synthetic accounts, bounded keys and loopback mock only; mode=" + mode)
}
