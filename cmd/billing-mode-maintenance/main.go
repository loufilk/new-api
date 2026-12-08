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
	action := flag.String("action", "status", "status, enable, enroll, resolve, close-gates")
	expected := flag.Int64("expected-revision", -1, "current mode revision")
	actor := flag.Int("actor", 0, "authorized root operator")
	planPath := flag.String("plan", "", "private closure plan")
	planSHA := flag.String("plan-sha256", "", "exact closure plan SHA256")
	after := flag.String("after", "", "resume request ID")
	afterUser := flag.Int("after-user", 0, "resume account ID")
	flag.Parse()
	common.InitEnv()
	db, err := model.OpenPrimaryForMaintenance(false)
	check(err)
	model.DB = db
	check(common.InitRedisClient())
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	check(model.ConfigureBillingModeGate(ctx, true))
	switch *action {
	case "status":
		v, err := model.BillingModeGateStatus(ctx)
		check(err)
		emit(v)
	case "enable":
		v, err := model.EnableRetainedStrictHandover(ctx, *expected, *actor)
		check(err)
		emit(v)
	case "enroll":
		next, count, err := model.EnrollBillingModeAccounts(ctx, *afterUser, 128)
		check(err)
		emit(map[string]any{"after_user": next, "processed": count})
	case "resolve", "close-gates":
		raw, err := os.ReadFile(*planPath)
		check(err)
		if *planSHA == "" || fmt.Sprintf("%x", sha256.Sum256(raw)) != *planSHA {
			check(fmt.Errorf("closure plan SHA256 mismatch"))
		}
		var plan model.BillingHistoricalClosurePlan
		check(common.Unmarshal(raw, &plan))
		if *action == "resolve" {
			next, results, err := model.ResolveHistoricalBillingPage(ctx, db, plan, *after, 128)
			charged, refunded, waived := 0, 0, 0
			for _, r := range results {
				charged += r.ChargedQuota
				refunded += r.RefundedQuota
				waived += r.WaivedQuota
			}
			emit(map[string]any{"after": next, "processed": len(results), "charged_quota": charged, "refunded_quota": refunded, "waived_quota": waived, "complete_page": err == nil})
			check(err)
		} else {
			count, err := model.CloseRetainedBillingGenerations(ctx, plan, 128)
			check(err)
			emit(map[string]any{"processed": count})
		}
	default:
		check(fmt.Errorf("invalid action"))
	}
}
func emit(v any) { raw, err := common.Marshal(v); check(err); fmt.Println(string(raw)) }
func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
