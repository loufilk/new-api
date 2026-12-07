// billing-projection runs a PG-only, opt-in reporting worker. It neither
// pays providers nor changes balances or the existing reporting interface.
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
	mode := flag.String("mode", "inspect", "inspect, migrate, once, or worker")
	batch := flag.Int("batch", 128, "bounded batch size (1..128)")
	pollInterval := flag.Duration("poll-interval", time.Second, "positive worker polling delay after a non-full batch")
	flag.Parse()
	if (*mode != "inspect" && *mode != "migrate" && *mode != "once" && *mode != "worker") || *batch < 1 || *batch > 128 {
		fmt.Fprintln(os.Stderr, "invalid mode or batch size")
		return 2
	}
	if *pollInterval <= 0 {
		fmt.Fprintln(os.Stderr, "poll interval must be positive")
		return 2
	}
	dsn := os.Getenv("SQL_DSN")
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		fmt.Fprintln(os.Stderr, "explicit PostgreSQL SQL_DSN required")
		return 2
	}
	// Do not log DSN errors or row data: they may include secrets/identifiers.
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), DisableAutomaticPing: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "PostgreSQL connection configuration failed")
		return 1
	}
	pool, err := db.DB()
	if err != nil {
		return 1
	}
	defer pool.Close()
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(1)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *mode == "once" || *mode == "worker" {
		if err := model.CheckBillingProjectionWorkerReady(ctx, db); err != nil {
			fmt.Fprintln(os.Stderr, "shadow projection worker not ready; verify primary PostgreSQL schema-v1 and role privileges")
			return 1
		}
	}
	processed := 0
	step := func() error {
		deadline, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		switch *mode {
		case "migrate":
			return model.MigrateBillingProjection(deadline, db)
		case "inspect":
			status, err := model.InspectBillingProjection(deadline, db)
			if err != nil {
				return err
			}
			raw, err := common.Marshal(status)
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		default:
			n, err := model.ProjectBillingBatch(deadline, db, *batch)
			if err != nil {
				return err
			}
			if *mode == "once" || n > 0 {
				fmt.Printf("{\"processed\":%d}\n", n)
			}
			processed = n
			return nil
		}
	}

	for {
		if ctx.Err() != nil {
			return 0
		}
		if err := step(); err != nil {
			if ctx.Err() != nil {
				return 0
			}
			fmt.Fprintln(os.Stderr, "shadow projection failed; events were retained; inspect PG schema, permissions and worker database logs")
			return 1
		}
		if *mode != "worker" {
			return 0
		}
		if processed == *batch {
			continue
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(*pollInterval):
		}
	}
}
