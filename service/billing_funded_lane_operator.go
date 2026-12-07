package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type fundedLaneOperatorGrant struct {
	LaneID           string `json:"lane_id"`
	Epoch            int64  `json:"epoch"`
	Generation       int64  `json:"generation"`
	UserID           int    `json:"user_id"`
	TokenID          int    `json:"token_id"`
	TokenFingerprint string `json:"token_fingerprint"`
	TokenRevision    int64  `json:"token_revision"`
	UserAuthVersion  int64  `json:"user_auth_version"`
	UserRevision     int64  `json:"user_revision"`
}

type fundedLaneOperatorCommand struct {
	Action            string                  `json:"action"`
	Grant             fundedLaneOperatorGrant `json:"grant"`
	TransferID        string                  `json:"transfer_id,omitempty"`
	Quota             int                     `json:"quota,omitempty"`
	LeaseExpiresAt    int64                   `json:"lease_expires_at,omitempty"`
	PreviousLease     int64                   `json:"previous_lease,omitempty"`
	MaxPending        int                     `json:"max_pending,omitempty"`
	MaxReservedQuota  int                     `json:"max_reserved_quota,omitempty"`
	ReturnID          string                  `json:"return_id,omitempty"`
	FundingTransferID string                  `json:"funding_transfer_id,omitempty"`
}

// RunFundedLaneMaintenance is an explicit offline operator command in the
// exact qualified gateway executable. It exposes no HTTP endpoint and accepts
// no raw customer or upstream Key. Replays require the original allocation,
// transfer/return ID and complete identity. It performs no installation/DDL.
func RunFundedLaneMaintenance(ctx context.Context, input io.Reader, output io.Writer) error {
	s := fundedLaneServing.Load()
	if s == nil || input == nil || output == nil {
		return model.ErrFundedLaneV1Unavailable
	}
	raw, err := io.ReadAll(io.LimitReader(input, 16385))
	if err != nil || len(raw) == 0 || len(raw) > 16384 {
		return errors.New("invalid funded lane maintenance command")
	}
	fields, err := paidLaneJSONFields(raw)
	if err != nil {
		return errors.New("invalid funded lane maintenance command")
	}
	var action string
	if common.Unmarshal(fields["action"], &action) != nil {
		return errors.New("invalid funded lane maintenance action")
	}
	required := []string{"action", "grant"}
	switch action {
	case "fund":
		required = append(required, "transfer_id", "quota", "lease_expires_at", "max_pending", "max_reserved_quota")
	case "close":
		required = append(required, "return_id", "funding_transfer_id")
	case "renew":
		required = append(required, "previous_lease", "lease_expires_at")
	case "stop", "snapshot":
	default:
		return errors.New("unknown funded lane maintenance action")
	}
	if _, err := strictFundedLaneObject(raw, required...); err != nil {
		return errors.New("invalid funded lane maintenance command fields")
	}
	if _, err := strictFundedLaneObject(fields["grant"], "lane_id", "epoch", "generation", "user_id", "token_id",
		"token_fingerprint", "token_revision", "user_auth_version", "user_revision"); err != nil {
		return errors.New("invalid funded lane original grant identity")
	}
	var command fundedLaneOperatorCommand
	if common.DecodeJsonStrict(bytes.NewReader(raw), &command) != nil || !s.users[command.Grant.UserID] {
		return errors.New("invalid funded lane maintenance command")
	}
	g := command.Grant
	ref := model.PaidLaneV1GrantRef{LaneID: g.LaneID, Epoch: g.Epoch, Generation: g.Generation,
		UserID: g.UserID, TokenID: g.TokenID, TokenFingerprint: g.TokenFingerprint,
		TokenRevision: g.TokenRevision, UserAuthVersion: g.UserAuthVersion, UserRevision: g.UserRevision}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result any
	switch command.Action {
	case "fund":
		result, err = s.runtime.FundGrant(bounded, ref, command.TransferID, command.Quota, command.LeaseExpiresAt,
			model.FundedLaneV1GrantLimits{MaxPending: command.MaxPending, MaxReservedQuota: command.MaxReservedQuota})
	case "stop":
		result, err = s.runtime.StopGrant(bounded, ref)
	case "renew":
		result, err = s.runtime.RenewGrant(bounded, ref, command.PreviousLease, command.LeaseExpiresAt)
	case "snapshot":
		result, err = s.runtime.SnapshotGrant(bounded, ref)
	case "close":
		// Stop is separately acknowledged before inventory-based return. Any
		// held/dispatched/review owner keeps the grant and its escrow intact.
		if _, err = s.runtime.StopGrant(bounded, ref); err == nil {
			result, err = s.runtime.CloseGrant(bounded, ref, command.ReturnID, command.FundingTransferID)
		}
	default:
		return errors.New("unknown funded lane maintenance action")
	}
	if err != nil {
		return err
	}
	wire, err := common.Marshal(struct {
		Schema string `json:"schema"`
		Action string `json:"action"`
		Result any    `json:"result"`
	}{"funded-lane-maintenance-v1", command.Action, result})
	if err != nil {
		return err
	}
	_, err = output.Write(append(wire, '\n'))
	return err
}

func ConfigureBillingSettlementBatcher(raw string) (func(context.Context) error, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 4096 {
		return nil, errors.New("invalid settlement batch manifest")
	}
	fields, err := paidLaneJSONFields([]byte(raw))
	if err != nil {
		return nil, err
	}
	for key := range fields {
		switch key {
		case "max_batch", "window_ms", "max_pending", "workers", "transaction_timeout_ms", "trace":
		default:
			return nil, errors.New("invalid settlement batch manifest field")
		}
	}
	var config struct {
		MaxBatch   int  `json:"max_batch"`
		WindowMS   int  `json:"window_ms"`
		MaxPending int  `json:"max_pending"`
		Workers    int  `json:"workers"`
		TimeoutMS  int  `json:"transaction_timeout_ms"`
		Trace      bool `json:"trace"`
	}
	if common.DecodeJsonStrict(bytes.NewBufferString(raw), &config) != nil || config.WindowMS < 0 || config.WindowMS > 100 ||
		config.TimeoutMS < 0 || config.TimeoutMS > 5000 {
		return nil, errors.New("invalid settlement batch manifest")
	}
	return StartBillingSettlementBatcher(context.Background(), BillingSettlementBatchConfig{
		MaxBatch: config.MaxBatch, Window: time.Duration(config.WindowMS) * time.Millisecond,
		MaxPending: config.MaxPending, Workers: config.Workers, TransactionTimeout: time.Duration(config.TimeoutMS) * time.Millisecond,
		Trace: config.Trace,
	})
}
