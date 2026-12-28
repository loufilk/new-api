package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
)

// QualitySample deliberately excludes log content, credentials and user identifiers.
type QualitySample struct {
	ChannelID          int
	Model, Group       string
	CreatedAt          int64
	Output, Seconds    int
	Declaration        string
	InvalidDeclaration bool
}

func ReadQualitySamples(ctx context.Context, start, end int64, visit func(QualitySample) error) error {
	const maxChannels = 10000
	const maxRows = 500000
	var ids []int
	if err := DB.WithContext(ctx).Model(&Channel{}).Where("status = ? AND id > 0", common.ChannelStatusEnabled).Limit(maxChannels+1).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > maxChannels {
		return errors.New("channel limit exceeded")
	}
	// Other is text. A database JSON cast can fail the entire window on one
	// malformed value or escaped NUL. Decode only bounded candidates locally.
	const candidate = `CASE WHEN other LIKE '%"response_model"%' THEN CASE WHEN length(other) <= 65536 THEN other ELSE '{' END ELSE '' END`
	rows, err := LOG_DB.WithContext(ctx).Model(&Log{}).
		Select("channel_id, model_name, coalesce("+logGroupCol+", ''), created_at, coalesce(completion_tokens,0), coalesce(use_time,0), "+candidate).
		Where("created_at >= ? AND created_at < ? AND type = ? AND channel_id IN ? AND model_name <> ''", start, end, LogTypeConsume, ids).
		Limit(maxRows + 1).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for n := 0; rows.Next(); n++ {
		if n >= maxRows {
			return errors.New("quality sample limit exceeded")
		}
		var s QualitySample
		var metadata string
		if err := rows.Scan(&s.ChannelID, &s.Model, &s.Group, &s.CreatedAt, &s.Output, &s.Seconds, &metadata); err != nil {
			return err
		}
		if metadata != "" {
			var fields struct {
				Admin struct {
					Declaration common.RawMessage `json:"response_model"`
				} `json:"admin_info"`
				Legacy common.RawMessage `json:"response_model"`
			}
			if common.UnmarshalJsonStr(metadata, &fields) != nil {
				s.InvalidDeclaration = true
			} else {
				raw := fields.Admin.Declaration
				if len(raw) == 0 {
					raw = fields.Legacy
				}
				s.Declaration = string(raw)
			}
		}
		if err := visit(s); err != nil {
			return err
		}
	}
	return rows.Err()
}
