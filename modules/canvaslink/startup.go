package canvaslink

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// CheckSchema runs once on the admin/combined process before serving. The
// migrator owns DDL; serving credentials need only DML grants on these tables.
func CheckSchema(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("canvas link database is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, value := range []any{&Code{}, &Binding{}, &TextBinding{}} {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(value); err != nil {
			return err
		}
		rows, err := db.WithContext(ctx).Model(value).Select(statement.Schema.DBNames).Limit(0).Rows()
		if err != nil {
			return fmt.Errorf("canvas link schema is not ready; run CORE_IM21_MIGRATION_MODE=migrate with the current image first: %w", err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
