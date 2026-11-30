package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Setting keys in the settings table.
const (
	// SettingFlowRetentionDays is how many days raw flow records are kept,
	// stored as a JSON number.
	SettingFlowRetentionDays = "flow_retention_days"
)

// LoadSetting decodes the JSON value stored under key into dst. It reports
// false, leaving dst unchanged, if the setting has never been saved.
func LoadSetting(ctx context.Context, pool *pgxpool.Pool, key string, dst any) (bool, error) {
	var raw []byte
	err := pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load setting %s: %w", key, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, fmt.Errorf("load setting %s: %w", key, err)
	}
	return true, nil
}
