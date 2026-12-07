package model

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

const (
	// BatchUpdateTypeUserQuota 保留枚举槽位以兼容上游枚举序号与批量存储结构。
	// 三账户账本语义下 users.quota 只是 paid+bonus+affiliate 的兼容镜像，
	// 只能由 CreditQuota*/DebitQuota* 在同一事务内维护，因此 batchUpdate
	// 不会刷新该类型（见 batchUpdate）；user quota 预扣 API 已 fail-closed
	// （TryReserveUserQuota），不再向该队列写入增量。
	BatchUpdateTypeUserQuota = iota
	BatchUpdateTypeTokenQuota
	BatchUpdateTypeUsedQuota
	BatchUpdateTypeChannelUsedQuota
	BatchUpdateTypeRequestCount
	BatchUpdateTypeCount // if you add a new type, you need to add a new map and a new lock
)

var batchUpdateStores []map[int]int
var batchUpdateLocks []sync.Mutex

// Process-local write outcomes survive later empty flushes. This is not a
// durable retry queue: an ambiguous arithmetic update must never be replayed.
var runtimeBatchWrites = newBatchWriterDrainWitness(1)

func init() {
	for range BatchUpdateTypeCount {
		batchUpdateStores = append(batchUpdateStores, make(map[int]int))
		batchUpdateLocks = append(batchUpdateLocks, sync.Mutex{})
	}
}

func InitBatchUpdater() {
	gopool.Go(func() {
		for {
			time.Sleep(time.Duration(common.BatchUpdateInterval) * time.Second)
			batchUpdate()
		}
	})
}

func addNewRecord(type_ int, id int, value int) {
	batchUpdateLocks[type_].Lock()
	defer batchUpdateLocks[type_].Unlock()
	old, ok := batchUpdateStores[type_][id]
	if !ok {
		batchUpdateStores[type_][id] = value
		return
	}

	sum := old + value
	if (value > 0 && sum < old) || (value < 0 && sum > old) {
		runtimeBatchWrites.mu.Lock()
		runtimeBatchWrites.report.CounterOverflow = true
		runtimeBatchWrites.mu.Unlock()
		common.SysError(common.LogText("batch update overflow: type=%d id=%d old=%d value=%d", type_, id, old, value))
		if value > 0 {
			sum = math.MaxInt
		} else {
			sum = math.MinInt
		}
	}
	batchUpdateStores[type_][id] = sum
}

func batchUpdate() {
	batchUpdateWithDrainWitness(nil)
}

// Every batch contributes to ordinary shutdown status. An optional scoped
// witness observes the same attempts without applying or retrying them twice.
func batchUpdateWithDrainWitness(witness *batchWriterDrainWitness) {
	runtimeBatchWrites.observe(func(counts *batchWriteCounts) {
		if witness == nil {
			collectAndApplyBatch(counts)
			return
		}
		witness.observe(func(scoped *batchWriteCounts) {
			defer func() { *counts = *scoped }()
			collectAndApplyBatch(scoped)
		})
	})
}

func collectAndApplyBatch(counts *batchWriteCounts) {
	// check if there's any data to update
	hasData := false
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		if len(batchUpdateStores[i]) > 0 {
			hasData = true
			batchUpdateLocks[i].Unlock()
			break
		}
		batchUpdateLocks[i].Unlock()
	}

	if !hasData {
		return
	}

	common.SysLog(common.LogText("batch update started"))
	stores := make([]map[int]int, BatchUpdateTypeCount)
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		stores[i] = batchUpdateStores[i]
		batchUpdateStores[i] = make(map[int]int)
		batchUpdateLocks[i].Unlock()
	}

	applyDetachedBatch(stores, batchWriteAttempts{
		token:   increaseTokenQuotaResult,
		channel: updateChannelUsedQuota,
		user:    updateUserUsedQuotaAndRequestCount,
	}, counts)
}

type batchWriteAttempts struct {
	token   func(id, quota int) *gorm.DB
	channel func(id, quota int) *gorm.DB
	user    func(id, quota, count int) *gorm.DB
}

func applyDetachedBatch(stores []map[int]int, writes batchWriteAttempts, counts *batchWriteCounts) {
	if counts != nil {
		counts.countDetached(stores)
	}
	for i, store := range stores {
		if i == BatchUpdateTypeUsedQuota || i == BatchUpdateTypeRequestCount {
			continue
		}
		for key, value := range store {
			switch i {
			case BatchUpdateTypeTokenQuota:
				result := writes.token(key, value)
				counts.record(result)
				if result.Error != nil {
					common.SysLog(common.LogText("failed to batch update token quota: %s", result.Error.Error()))
				}
			case BatchUpdateTypeChannelUsedQuota:
				counts.record(writes.channel(key, value))
			}
		}
	}

	usedQuotaStore := stores[BatchUpdateTypeUsedQuota]
	requestCountStore := stores[BatchUpdateTypeRequestCount]

	userIDs := make(map[int]struct{}, len(usedQuotaStore)+len(requestCountStore))
	for key := range usedQuotaStore {
		userIDs[key] = struct{}{}
	}
	for key := range requestCountStore {
		userIDs[key] = struct{}{}
	}
	for key := range userIDs {
		counts.record(writes.user(key, usedQuotaStore[key], requestCountStore[key]))
	}
	common.SysLog(common.LogText("batch update finished"))
}

func RecordExist(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return false, err
}

func shouldUpdateRedis(fromDB bool, err error) bool {
	return common.RedisEnabled && fromDB && err == nil
}
