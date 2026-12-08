package main

import (
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"os"
	"time"
)

func main() {
	path := flag.String("manifest", "", "private approved JSON manifest")
	expected := flag.String("sha256", "", "required exact file SHA-256 for apply")
	apply := flag.Bool("apply", false, "apply all approved deductions atomically")
	flag.Parse()
	raw, err := os.ReadFile(*path)
	if err != nil {
		fail(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	var manifest model.HistoricalDebitManifest
	if err = common.Unmarshal(raw, &manifest); err != nil {
		fail(err)
	}
	if !*apply {
		out, err := common.Marshal(map[string]any{"sha256": digest, "manifest": manifest, "applied": false})
		if err != nil {
			fail(err)
		}
		fmt.Println(string(out))
		return
	}
	if *expected == "" || *expected != digest {
		fail(fmt.Errorf("approved manifest SHA-256 does not match"))
	}
	common.InitEnv()
	db, err := model.OpenPrimaryForMaintenance(false)
	if err != nil {
		fail(err)
	}
	model.DB = db
	if err = common.InitRedisClient(); err != nil {
		fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	results, err := model.ApplyApprovedHistoricalDebits(ctx, db, manifest)
	if err != nil {
		fail(err)
	}
	// A failed cache invalidation must be visible after commit. Replaying the exact
	// manifest repairs this step without a second debit.
	if common.RedisEnabled {
		keys := make([]string, 0, len(results))
		for _, r := range results {
			keys = append(keys, fmt.Sprintf("user:%d", r.UserID))
		}
		if err = common.RDB.Del(ctx, keys...).Err(); err != nil {
			fail(fmt.Errorf("debits committed; cache invalidation needs exact replay: %w", err))
		}
	}
	out, err := common.Marshal(map[string]any{"sha256": digest, "applied": true, "results": results})
	if err != nil {
		fail(err)
	}
	fmt.Println(string(out))
}
func fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
