package authz

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/casbin/casbin/v3"
	casbinmodel "github.com/casbin/casbin/v3/model"
	"gorm.io/gorm"
)

var (
	enforcerMu sync.RWMutex
	enforcer   *casbin.SyncedEnforcer
)

const modelText = `
[request_definition]
r = sub, obj, act

[policy_definition]
p = sub, obj, act, eft

[policy_effect]
e = some(where (p.eft == allow))

[matchers]
m = r.sub == p.sub && r.obj == p.obj && r.act == p.act && p.eft == "allow"
`

func Init(db *gorm.DB) error {
	return initialize(db, common.IsMasterNode)
}

// InitFromDatabase loads the deployed policy without rewriting roles or rules.
// Standalone runtime ownership must not grant schema/policy initialization.
func InitFromDatabase(db *gorm.DB) error {
	return initialize(db, false)
}

func initialize(db *gorm.DB, seedBuiltIns bool) error {
	m, err := casbinmodel.NewModelFromString(modelText)
	if err != nil {
		return err
	}
	var e *casbin.SyncedEnforcer
	if seedBuiltIns {
		// Serving peers may reload at any time during startup.
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := seedBuiltInRoles(tx); err != nil {
				return err
			}
			if err := resetBuiltInRolePolicies(tx); err != nil {
				return err
			}
			var loadErr error
			e, loadErr = casbin.NewSyncedEnforcer(m, newGormAdapter(tx))
			if loadErr != nil {
				return loadErr
			}
			e.EnableAutoSave(true)
			return seedDefaultPolicies(e)
		})
	} else {
		e, err = casbin.NewSyncedEnforcer(m, newGormAdapter(db))
	}
	if err != nil {
		return err
	}
	// Future policy changes and reloads use the live pool after commit.
	e.SetAdapter(newGormAdapter(db))
	e.EnableAutoSave(true)

	enforcerMu.Lock()
	enforcer = e
	enforcerMu.Unlock()

	return nil
}

func currentEnforcer() *casbin.SyncedEnforcer {
	enforcerMu.RLock()
	defer enforcerMu.RUnlock()
	return enforcer
}

func ReloadPolicy() error {
	enforcerMu.Lock()
	defer enforcerMu.Unlock()
	if enforcer == nil {
		return fmt.Errorf("authz enforcer is not initialized")
	}
	return enforcer.LoadPolicy()
}

// StartPolicySync periodically reloads the authorization policy from the database.
// The enforcer keeps an in-memory snapshot, and permission changes are written
// straight to the DB (see SetUserPermissionsInTx) with only the local node's
// snapshot refreshed afterwards. Without this loop other instances in a
// multi-node deployment would keep serving stale permissions (including not
// honoring a revoked grant) until restart. Mirrors model.SyncOptions polling.
func StartPolicySync(frequency int) {
	if frequency <= 0 {
		return
	}
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		if err := ReloadPolicy(); err != nil {
			common.SysError(common.LogText("failed to reload authz policy: %s", err.Error()))
		}
	}
}
