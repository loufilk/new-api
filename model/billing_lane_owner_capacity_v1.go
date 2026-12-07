package model

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// A grant's complete retained history must remain inside the same bound used
// by used-grant closure. This is a lifetime owner limit, not an in-flight cap.
// SQL 08 enforces it under the grant lock; SQL 17 enforces the close receipt.
const billingLaneV1OwnerCapacity = 4096

// ErrBillingLaneV1GrantFull requires stopping admission to this original grant,
// resolving its existing owners, and rotating after its exact durable close.
// It never authorizes a wallet fallback, deleting history or redispatching an
// earlier request. A receipt without a COMMIT acknowledgement remains unknown.
var ErrBillingLaneV1GrantFull = errors.New("lane grant request history is full; drain and rotate the original grant")

func classifyBillingLaneV1OwnerCapacityError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.SchemaName == "public" &&
		pgErr.TableName == "billing_finalizations" && pgErr.ConstraintName == "billing_lane_owner_capacity_v1" {
		return errors.Join(ErrBillingLaneV1GrantFull, err)
	}
	return err
}
