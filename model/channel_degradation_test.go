package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelDegradationPostgres(t *testing.T) {
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires TEST_MODEL_POSTGRES_DSN")
	}
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	oldDB, oldLog := DB, LOG_DB
	defer func() { DB, LOG_DB = oldDB, oldLog }()
	DB, LOG_DB = tx, tx
	require.NoError(t, tx.Exec(`CREATE TEMP TABLE channels(id int,status int); INSERT INTO channels VALUES(1,1),(2,2);
 CREATE TEMP TABLE logs(created_at bigint, type int, channel_id int, model_name text, "group" text,completion_tokens int,use_time int,other text);
 INSERT INTO logs VALUES (10,2,1,'m','g',3,1,'{"admin_info":{"response_model":{"returned_model":"x"},"private":"secret"}}'),
 (11,2,2,'m','g',2,1,''),(11,3,1,'m','g',2,1,''),(12,2,1,'m','g',2,1,''),(9,2,1,'m','g',2,1,'')`).Error)
	var got []QualitySample
	require.NoError(t, ReadQualitySamples(t.Context(), 10, 12, func(s QualitySample) error { got = append(got, s); return nil }))
	require.Len(t, got, 1)
	assert.JSONEq(t, `{"returned_model":"x"}`, got[0].Declaration)
	assert.Equal(t, "g", got[0].Group)
	assert.Equal(t, 3, got[0].Output)

	require.NoError(t, tx.Exec(`INSERT INTO logs VALUES
 (10,2,1,'m','g',3,1,'{"other":"\u0000","admin_info":{"response_model":{"returned_model":"x"}}}'),
 (10,2,1,'m','g',3,1,'{"response_model":')`).Error)
	got = nil
	require.NoError(t, ReadQualitySamples(t.Context(), 10, 12, func(s QualitySample) error { got = append(got, s); return nil }))
	require.Len(t, got, 3)
	invalid, valid := 0, 0
	for _, s := range got {
		if s.InvalidDeclaration {
			invalid++
		} else {
			valid++
			assert.JSONEq(t, `{"returned_model":"x"}`, s.Declaration)
		}
		assert.NotContains(t, s.Declaration, "other")
	}
	assert.Equal(t, 1, invalid)
	assert.Equal(t, 2, valid)
}
