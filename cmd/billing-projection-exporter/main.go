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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() { os.Exit(run()) }

func run() int {
	mode := flag.String("mode", "disabled", "disabled, migrate, inspect, once, or worker; never automatic")
	sinkID := flag.String("sink", "", "approved stable consumer name")
	batch := flag.Int("batch", 32, "bounded analytical batch, 1..128")
	chTransport := flag.String("ch-transport", "legacy", "legacy or isolated pinned-qualification")
	flag.Parse()
	if *mode == "disabled" {
		fmt.Println("analytical export disabled")
		return 0
	}
	if (*mode != "migrate" && *mode != "inspect" && *mode != "once" && *mode != "worker") || *batch < 1 || *batch > 128 || os.Getenv("BILLING_EXPORT_APPROVED") != "true" {
		fmt.Fprintln(os.Stderr, "invalid export mode/limit or explicit approval missing")
		return 2
	}
	if *chTransport != "legacy" && (*chTransport != pinnedQualificationTransport || (*mode != "once" && *mode != "worker")) {
		fmt.Fprintln(os.Stderr, "invalid ClickHouse transport profile for export mode")
		return 2
	}
	dsn := os.Getenv("BILLING_EXPORT_PG_DSN")
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		fmt.Fprintln(os.Stderr, "independent export PostgreSQL DSN required")
		return 2
	}
	var sink *billingprojection.Sink
	if *mode != "migrate" {
		config := billingprojection.Config{Endpoint: os.Getenv("BILLING_EXPORT_CH_ENDPOINT"), AllowedHostname: os.Getenv("BILLING_EXPORT_CH_ALLOWED_HOST"),
			Database: os.Getenv("BILLING_EXPORT_CH_DATABASE"), Table: os.Getenv("BILLING_EXPORT_CH_TABLE"), Namespace: os.Getenv("BILLING_EXPORT_NAMESPACE"),
			Username: os.Getenv("BILLING_EXPORT_CH_USER"), Password: os.Getenv("BILLING_EXPORT_CH_PASSWORD"), AllowLoopbackHTTP: os.Getenv("BILLING_EXPORT_LOOPBACK_TEST") == "true", Timeout: 10 * time.Second}
		if *chTransport == pinnedQualificationTransport {
			trust, err := loadPinnedWriterTrust(os.Getenv("BILLING_EXPORT_CH_QA_CA_FILE"), os.Getenv("BILLING_EXPORT_CH_QA_LEAF_SHA256"))
			if err != nil {
				fmt.Fprintln(os.Stderr, "invalid isolated ClickHouse writer trust")
				return 2
			}
			config.WriterTLS = trust
		}
		var err error
		sink, err = billingprojection.New(config)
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
	if *mode == "inspect" {
		step, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		status, err := model.InspectBillingProjectionDelivery(step, db, *sinkID, sink.DestinationHash())
		if err != nil {
			fmt.Fprintln(os.Stderr, "analytical backlog inspection failed")
			return 1
		}
		encoded, err := common.Marshal(status)
		if err != nil {
			return 1
		}
		fmt.Println(string(encoded))
		if status.FailedPending > 0 {
			return 3
		}
		return 0
	}
	for {
		if ctx.Err() != nil {
			return 0
		}
		step, done := context.WithTimeout(ctx, 25*time.Second)
		result, err := exportBatch(step, db, sink, *sinkID, *batch, os.Getenv("BILLING_EXPORT_NAMESPACE"))
		done()
		fmt.Printf("{\"claimed\":%d,\"acknowledged\":%d,\"deferred\":%d}\n", result.Claimed, result.Acknowledged, result.Deferred)
		if err != nil {
			fmt.Fprintln(os.Stderr, "analytical delivery unconfirmed; source events and claims retained, no funds changed")
			return 1
		}
		if result.Deferred > 0 {
			fmt.Fprintln(os.Stderr, "analytical_backlog_requires_attention")
		}
		if *mode == "once" {
			inspect, stop := context.WithTimeout(ctx, 5*time.Second)
			status, err := model.InspectBillingProjectionDelivery(inspect, db, *sinkID, sink.DestinationHash())
			stop()
			if err != nil {
				fmt.Fprintln(os.Stderr, "analytical backlog inspection failed")
				return 1
			}
			encoded, err := common.Marshal(status)
			if err != nil {
				return 1
			}
			fmt.Printf("{\"final_inspection\":%s,\"backlog_drained\":%t}\n", encoded, status.Pending == 0)
			if result.Deferred > 0 || status.FailedPending > 0 {
				return 3
			}
			return 0
		}
		// A full healthy batch proves more work may already be queued. Drain it
		// without imposing a batch-per-second ceiling below normal relay load.
		// Failed/contended batches retain the delay and durable retry deadlines.
		if result.Claimed == *batch && result.Acknowledged == result.Claimed && result.Deferred == 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(time.Second):
		}
	}
}

// Counters describe this batch only. A successful healthy insert does not make
// a deferred/unknown sibling delivered or qualify the whole analytical backlog.
type exportResult struct{ Claimed, Acknowledged, Deferred int }

// First-attempt rows retain the existing bounded batch. Previously failed rows
// are isolated, so one deterministic sink rejection cannot repeatedly poison
// healthy siblings. This groups analytics only; it never repeats model calls.
func projectionDeliveryGroups(claims []model.BillingProjectionClaim) [][]model.BillingProjectionClaim {
	fresh := make([]model.BillingProjectionClaim, 0, len(claims))
	retries := make([][]model.BillingProjectionClaim, 0, len(claims))
	for _, c := range claims {
		if c.PriorFailures > 0 {
			retries = append(retries, []model.BillingProjectionClaim{c})
		} else {
			fresh = append(fresh, c)
		}
	}
	groups := make([][]model.BillingProjectionClaim, 0, len(retries)+1)
	if len(fresh) > 0 {
		groups = append(groups, fresh)
	}
	return append(groups, retries...)
}

func exportBatch(ctx context.Context, db *gorm.DB, sink *billingprojection.Sink, id string, batch int, namespace string) (exportResult, error) {
	var result exportResult
	destination := sink.DestinationHash()
	if err := model.BindBillingProjectionSink(ctx, db, id, destination); err != nil {
		return result, err
	}
	claimed, err := model.ClaimBillingProjectionDeliveryBatch(ctx, db, id, destination, batch, 120*time.Second)
	if err != nil {
		return result, err
	}
	result.Claimed, result.Deferred = len(claimed.Claims), claimed.Deferred
	for _, group := range projectionDeliveryGroups(claimed.Claims) {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		wire := make([]billingprojection.Event, 0, len(group))
		valid := make([]model.BillingProjectionClaim, 0, len(group))
		for _, c := range group {
			e := billingprojection.Event{Namespace: namespace, RequestID: c.Event.RequestID, UserID: c.Event.UserID, Source: c.Event.Source, ActualQuota: c.Event.ActualQuota, SettledAt: c.Event.SettledAt, Version: c.Event.Version}
			if err := e.Seal(); err != nil {
				ok, err := model.DeferBillingProjectionDelivery(ctx, db, id, destination, c, model.ProjectionFailureWireRejected)
				if err != nil {
					return result, err
				}
				if !ok {
					return result, errors.New("analytical deferral expired or superseded")
				}
				result.Deferred++
				continue
			}
			wire, valid = append(wire, e), append(valid, c)
		}
		if len(valid) == 0 {
			continue
		}
		// One synchronous insert, OUTSIDE a PG transaction. A timeout/partial sink
		// write remains UNKNOWN. Even when deferral persists it never authorizes ACK.
		if err := sink.Insert(ctx, wire); err != nil {
			for _, c := range valid {
				ok, err := model.DeferBillingProjectionDelivery(ctx, db, id, destination, c, model.ProjectionFailureInsertUnconfirmed)
				if err != nil {
					return result, err
				}
				if !ok {
					return result, errors.New("analytical deferral expired or superseded")
				}
				result.Deferred++
			}
			continue
		}
		for _, c := range valid {
			ok, err := model.AcknowledgeBillingProjectionDelivery(ctx, db, id, destination, c)
			if err != nil {
				return result, err
			}
			if !ok {
				return result, errors.New("analytical ACK expired or superseded")
			}
			result.Acknowledged++
		}
	}
	return result, nil
}
