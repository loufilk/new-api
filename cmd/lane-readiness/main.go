// lane-readiness is an explicitly invoked read-only escrow qualification tool.
// It is never called by gateway startup and cannot authorize activation.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/internal/lanequalification"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() { os.Exit(run()) }

func run() int {
	schema := flag.String("schema", "public", "exact PostgreSQL schema to inspect")
	timeout := flag.Duration("timeout", 5*time.Second, "entire snapshot deadline (1s..1m)")
	requireClear := flag.Bool("require-clear", false, "exit 2 if legacy escrow is not fully drained; never approves activation")
	flag.Parse()
	dsn := os.Getenv("LANE_INSPECT_PG_DSN")
	if (!strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://")) || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "set LANE_INSPECT_PG_DSN to an authorized isolated PostgreSQL database")
		return 2
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "PostgreSQL inspection configuration unavailable")
		return 1
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	r, err := lanequalification.Inspect(ctx, db, *schema, *timeout)
	if err != nil {
		// Never print driver errors: a DSN, SQL detail, or row can carry secrets.
		fmt.Fprintln(os.Stderr, "lane inspection failed; no activation or financial action is authorized")
		return 1
	}
	if err = json.NewEncoder(os.Stdout).Encode(r); err != nil {
		return 1
	}
	if *requireClear && !r.LegacyEscrowClear {
		return 2
	}
	return 0
}
