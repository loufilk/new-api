//go:build billing_lane_original_key_fence_qa && scoped_chat_original_pg_qa

package model

// Refuse before either init can select a TestMain, open a connection or run a
// generic migration. Two fixture ownership models must never be combined.
func init() {
	panic("billing_lane_original_key_fence_qa and scoped_chat_original_pg_qa are mutually exclusive")
}
