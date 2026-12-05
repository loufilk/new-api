// billing-projection-exporter is an opt-in standalone analytical sink. It is
// never started by gateway startup, and cannot spend or recover wallet funds.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() { os.Exit(run()) }

func run() int {
	mode := flag.String("mode", "disabled", "disabled, migrate, once, or worker; never automatic")
	sinkID := flag.String("sink", "", "approved stable consumer name")
	batch := flag.Int("batch", 32, "bounded analytical batch, 1..128")
	flag.Parse()
	if *mode == "disabled" {
		fmt.Println("analytical export disabled")
		return 0
	}
	if (*mode != "migrate" && *mode != "once" && *mode != "worker") || *batch < 1 || *batch > 128 || os.Getenv("BILLING_EXPORT_APPROVED") != "true" {
		fmt.Fprintln(os.Stderr, "invalid export mode/limit or explicit approval missing")
		return 2
	}
	dsn := os.Getenv("BILLING_EXPORT_PG_DSN")
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		fmt.Fprintln(os.Stderr, "independent export PostgreSQL DSN required")
		return 2
	}
	var sink *billingprojection.Sink
	if *mode != "migrate" {
		var err error
		sink, err = billingprojection.New(billingprojection.Config{Endpoint: os.Getenv("BILLING_EXPORT_CH_ENDPOINT"), AllowedHostname: os.Getenv("BILLING_EXPORT_CH_ALLOWED_HOST"),
			Database: os.Getenv("BILLING_EXPORT_CH_DATABASE"), Table: os.Getenv("BILLING_EXPORT_CH_TABLE"), Namespace: os.Getenv("BILLING_EXPORT_NAMESPACE"),
			Username: os.Getenv("BILLING_EXPORT_CH_USER"), Password: os.Getenv("BILLING_EXPORT_CH_PASSWORD"), AllowLoopbackHTTP: os.Getenv("BILLING_EXPORT_LOOPBACK_TEST") == "true", Timeout: 10 * time.Second})
		if err != nil || *sinkID == "" {
			fmt.Fprintln(os.Stderr, "invalid approved analytics destination or sink ID")
			return 2
		}
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), DisableAutomaticPing: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "export database configuration failed")
		return 1
	}
	pool, err := db.DB()
	if err != nil {
		return 1
	}
	defer pool.Close()
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(1)
	pool.SetConnMaxLifetime(10 * time.Minute)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *mode == "migrate" {
		step, done := context.WithTimeout(ctx, 35*time.Second)
		defer done()
		if model.MigrateBillingProjectionDelivery(step, db) != nil {
			fmt.Fprintln(os.Stderr, "export cursor migration failed")
			return 1
		}
		return 0
	}
	for {
		step, done := context.WithTimeout(ctx, 25*time.Second)
		n, err := exportBatch(step, db, sink, *sinkID, *batch, os.Getenv("BILLING_EXPORT_NAMESPACE"))
		done()
		if err != nil {
			fmt.Fprintln(os.Stderr, "analytical delivery unconfirmed; source events and claims retained, no funds changed")
			return 1
		}
		fmt.Printf("{\"acknowledged\":%d}\n", n)
		if *mode == "once" {
			return 0
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(time.Second):
		}
	}
}

func exportBatch(ctx context.Context, db *gorm.DB, sink *billingprojection.Sink, id string, batch int, namespace string) (int, error) {
	if err := model.BindBillingProjectionSink(ctx, db, id, sink.DestinationHash()); err != nil {
		return 0, err
	}
	claims, err := model.ClaimBillingProjectionDeliveries(ctx, db, id, sink.DestinationHash(), batch, 120*time.Second)
	if err != nil || len(claims) == 0 {
		return 0, err
	}
	wire := make([]billingprojection.Event, 0, len(claims))
	for _, c := range claims {
		e := billingprojection.Event{Namespace: namespace, RequestID: c.Event.RequestID, UserID: c.Event.UserID, Source: c.Event.Source, ActualQuota: c.Event.ActualQuota, SettledAt: c.Event.SettledAt, Version: c.Event.Version}
		if err := e.Seal(); err != nil {
			return 0, err
		}
		wire = append(wire, e)
	}
	// This synchronous network write is OUTSIDE any PG transaction or row lock.
	if err := sink.Insert(ctx, wire); err != nil {
		return 0, err
	}
	acknowledged := 0
	for _, claim := range claims {
		ok, err := model.AcknowledgeBillingProjectionDelivery(ctx, db, id, sink.DestinationHash(), claim)
		if err != nil {
			return acknowledged, err
		}
		if !ok {
			return acknowledged, errors.New("analytical ACK expired or superseded")
		}
		acknowledged++
	}
	return acknowledged, nil
}
