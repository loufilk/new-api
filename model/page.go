package model

import "gorm.io/gorm"

// readPage reads ordered rows and their exact total inside the caller's snapshot.
// An empty later page can lie beyond the end. Only a short nonempty or first
// page proves its total without a separate count.
func readPage[T any](query *gorm.DB, offset, limit int) (rows []*T, total int64, err error) {
	if err = query.Session(&gorm.Session{}).Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	if offset >= 0 && len(rows) < limit && (offset == 0 || len(rows) > 0) {
		return rows, int64(offset) + int64(len(rows)), nil
	}
	if err = query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
