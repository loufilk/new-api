//go:build qa_ch_display_metadata_nodb

package model

import (
	"flag"
	"os"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/common"
)

// This opt-in limits TestMain to the already in-memory fixture. Its launcher
// must establish read-only, network-denied isolation before process startup.
func tryClickHouseDisplayMetadataQA(m *testing.M) (bool, int) {
	wantArgs := []string{
		"-test.v",
		"-test.count=1",
		"-test.parallel=1",
		"-test.run=^TestClickHouseDisplayLogPageReadEpoch$",
		"-test.timeout=65s",
	}
	wantEnv := []string{clickHouseDisplayMetadataQAEnv + "=epoch-metadata-only-v1"}

	// Inspect raw argv before parsing: the flag package accepts repeated
	// arguments and only exposes the final value after parsing.
	if flag.Parsed() || len(os.Args) != 1+len(wantArgs) ||
		!slices.Equal(os.Args[1:], wantArgs) || !slices.Equal(os.Environ(), wantEnv) ||
		laneKeyFenceQATestMain != nil || scopedOriginalPGTestMain != nil ||
		DB != nil || LOG_DB != nil || common.RDB != nil || displayLogPageReads.Load() != nil {
		return refuseClickHouseDisplayMetadataQA()
	}
	return true, m.Run()
}
