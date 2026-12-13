//go:build !qa_ch_display_metadata_nodb

package model

import (
	"os"
	"testing"
)

func tryClickHouseDisplayMetadataQA(_ *testing.M) (bool, int) {
	if _, present := os.LookupEnv(clickHouseDisplayMetadataQAEnv); present {
		return refuseClickHouseDisplayMetadataQA()
	}
	return false, 0
}
