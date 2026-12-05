// billing-projection-status is an opt-in, PG-only analytical queue inspector.
// It is not a worker, migrator, external sink client or gateway startup hook.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() { os.Exit(run()) }

func run() int {
	inspect := flag.Bool("inspect", false, "inspect one already-bound sink; defaults to disabled")
	sink := flag.String("sink", "", "existing approved analytical consumer name")
	batch := flag.Int("batch", 32, "inspect at most this many worker-eligible source events (1..128)")
	flag.Parse()
	if !*inspect {
		fmt.Println("analytical status disabled")
		return 0
	}
	if os.Getenv("BILLING_EXPORT_INSPECTION_APPROVED") != "true" || *sink == "" || *batch < 1 || *batch > 128 {
		fmt.Fprintln(os.Stderr, "status approval, sink and valid batch required")
		return 2
	}
	dsn := os.Getenv("BILLING_EXPORT_INSPECT_PG_DSN")
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		fmt.Fprintln(os.Stderr, "dedicated inspection PostgreSQL DSN required")
		return 2
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), DisableAutomaticPing: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "analytical status unavailable; no queue or time claim")
		return 1
	}
	pool, err := db.DB()
	if err != nil {
		fmt.Fprintln(os.Stderr, "analytical status unavailable; no queue or time claim")
		return 1
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, deadline := context.WithTimeout(ctx, 5*time.Second)
	defer deadline()
	status, err := model.InspectBillingProjectionDelivery(ctx, db, *sink, *batch)
	if err != nil {
		fmt.Fprintln(os.Stderr, "analytical status unavailable; verify sink binding, SELECT permission, schema or timeout")
		return 1
	}
	raw, err := common.Marshal(status)
	if err != nil {
		fmt.Fprintln(os.Stderr, "analytical status encoding failed")
		return 1
	}
	if _, err := fmt.Println(string(raw)); err != nil {
		return 1
	}
	return 0
}
