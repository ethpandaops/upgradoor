package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/ethpandaops/upgradoor/pkg/controller/fleet"
)

// LoadSettings returns defaults with every stored override applied. Every
// row was written by SaveSettings: one that is not a field of fleet.Settings
// or does not decode into its field is an error.
//
//nolint:gocritic // hugeParam: the by-value signature is fixed by the Store interface.
func (s *sqliteStore) LoadSettings(
	ctx context.Context, defaults fleet.Settings,
) (fleet.Settings, error) {
	overrides := make(map[string]json.RawMessage, 16)

	err := s.read(ctx, func(tx *sql.Tx) error {
		return queryRows(ctx, tx, `SELECT key, value FROM settings`, nil,
			func(row rowScanner) error {
				var key, value string
				if scanErr := row.Scan(&key, &value); scanErr != nil {
					return scanErr
				}

				overrides[key] = json.RawMessage(value)

				return nil
			})
	})
	if err != nil {
		return defaults, fmt.Errorf("store: load settings: %w", err)
	}

	settings := defaults

	if err := decodeFields(overrides, &settings); err != nil {
		return defaults, fmt.Errorf("store: load settings: %w", err)
	}

	return settings, nil
}

// SaveSettings stores one row per field of settings that differs from
// defaults and removes every other row.
//
//nolint:gocritic // hugeParam: the by-value signature is fixed by the Store interface.
func (s *sqliteStore) SaveSettings(ctx context.Context, defaults, settings fleet.Settings) error {
	base, err := encodeFields(&defaults)
	if err != nil {
		return fmt.Errorf("store: save settings: %w", err)
	}

	wanted, err := encodeFields(&settings)
	if err != nil {
		return fmt.Errorf("store: save settings: %w", err)
	}

	keys := make([]string, 0, len(wanted))

	for key, value := range wanted {
		if !bytes.Equal(value, base[key]) {
			keys = append(keys, key)
		}
	}

	sort.Strings(keys)

	err = s.write(ctx, func(tx *sql.Tx) error {
		_, txErr := tx.ExecContext(ctx, `DELETE FROM settings`)
		if txErr != nil {
			return txErr
		}

		for _, key := range keys {
			_, txErr = tx.ExecContext(ctx,
				`INSERT INTO settings (key, value) VALUES (?, ?)`, key, string(wanted[key]))
			if txErr != nil {
				return fmt.Errorf("setting %s: %w", key, txErr)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("store: save settings: %w", err)
	}

	return nil
}

// LoadHostGroupSettings returns the settings of every host group with
// stored rows. Like LoadSettings, a row that is not a field of
// fleet.HostGroupSettings or does not decode into it is an error.
func (s *sqliteStore) LoadHostGroupSettings(ctx context.Context) (map[string]fleet.HostGroupSettings, error) {
	rows := make(map[string]map[string]json.RawMessage, 8)

	err := s.read(ctx, func(tx *sql.Tx) error {
		return queryRows(ctx, tx, `SELECT grp, key, value FROM group_settings`, nil,
			func(row rowScanner) error {
				var hostGroup, key, value string
				if scanErr := row.Scan(&hostGroup, &key, &value); scanErr != nil {
					return scanErr
				}

				if rows[hostGroup] == nil {
					rows[hostGroup] = make(map[string]json.RawMessage, 8)
				}

				rows[hostGroup][key] = json.RawMessage(value)

				return nil
			})
	})
	if err != nil {
		return nil, fmt.Errorf("store: load host group settings: %w", err)
	}

	out := make(map[string]fleet.HostGroupSettings, len(rows))

	for hostGroup, fields := range rows {
		var gs fleet.HostGroupSettings
		if err := decodeFields(fields, &gs); err != nil {
			return nil, fmt.Errorf("store: load settings of host group %s: %w", hostGroup, err)
		}

		out[hostGroup] = gs
	}

	return out, nil
}

// SaveHostGroupSettings stores one row per field gs sets and removes the
// group's other rows. A field equal to the global value is stored too: the
// group keeps it when the global value changes.
func (s *sqliteStore) SaveHostGroupSettings(
	ctx context.Context, hostGroup string, gs *fleet.HostGroupSettings,
) error {
	if hostGroup == "" {
		return errors.New("store: save host group settings: the default host group has no settings of its own")
	}

	fields, err := encodeFields(gs)
	if err != nil {
		return fmt.Errorf("store: save settings of host group %s: %w", hostGroup, err)
	}

	err = s.write(ctx, func(tx *sql.Tx) error {
		_, txErr := tx.ExecContext(ctx, `DELETE FROM group_settings WHERE grp = ?`, hostGroup)
		if txErr != nil {
			return txErr
		}

		for _, key := range slices.Sorted(maps.Keys(fields)) {
			_, txErr = tx.ExecContext(ctx,
				`INSERT INTO group_settings (grp, key, value) VALUES (?, ?, ?)`,
				hostGroup, key, string(fields[key]))
			if txErr != nil {
				return fmt.Errorf("setting %s: %w", key, txErr)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("store: save settings of host group %s: %w", hostGroup, err)
	}

	return nil
}

// encodeFields returns the JSON encoding of every field v encodes, keyed by
// its JSON name.
func encodeFields(v any) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode settings: %w", err)
	}

	fields := make(map[string]json.RawMessage, 16)
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("decode settings: %w", err)
	}

	return fields, nil
}

// decodeFields decodes the fields keyed by their JSON name into v; a key
// that is not a field of v is an error.
func decodeFields(fields map[string]json.RawMessage, v any) error {
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	return decoder.Decode(v)
}

// DeployWindow returns the stored deployment window; the zero value when the
// store holds none.
func (s *sqliteStore) DeployWindow(ctx context.Context) (fleet.DeployWindowState, error) {
	var w fleet.DeployWindowState

	err := s.read(ctx, func(tx *sql.Tx) error {
		var err error

		w, err = readDeployWindow(ctx, tx)

		return err
	})
	if err != nil {
		return w, fmt.Errorf("store: deploy window: %w", err)
	}

	return w, nil
}

// StartDeployWindow opens the deployment window at at unless the store holds
// one, and returns the stored window.
func (s *sqliteStore) StartDeployWindow(ctx context.Context, at time.Time) (fleet.DeployWindowState, error) {
	var w fleet.DeployWindowState

	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO deploy_window (id, started_at) VALUES (1, ?) ON CONFLICT (id) DO NOTHING`, millis(at))
		if err != nil {
			return err
		}

		w, err = readDeployWindow(ctx, tx)

		return err
	})
	if err != nil {
		return w, fmt.Errorf("store: start deploy window: %w", err)
	}

	return w, nil
}

// ArmDeployWindow arms a stored window that is not armed at at and appends
// entry, in one transaction. armed is false when there was nothing to arm;
// then nothing is written.
func (s *sqliteStore) ArmDeployWindow(
	ctx context.Context, at time.Time, entry *fleet.AuditEntry,
) (armed bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		res, txErr := tx.ExecContext(ctx,
			`UPDATE deploy_window SET armed_at = ? WHERE id = 1 AND armed_at IS NULL`, millis(at))
		if txErr != nil {
			return txErr
		}

		n, txErr := res.RowsAffected()
		if txErr != nil || n == 0 {
			return txErr
		}

		armed = true

		_, txErr = insertAudit(ctx, tx, []fleet.AuditEntry{*entry})

		return txErr
	})
	if err != nil {
		return false, fmt.Errorf("store: arm deploy window: %w", err)
	}

	return armed, nil
}

func readDeployWindow(ctx context.Context, tx *sql.Tx) (fleet.DeployWindowState, error) {
	var (
		w       fleet.DeployWindowState
		started int64
		armed   sql.NullInt64
	)

	err := tx.QueryRowContext(ctx, `SELECT started_at, armed_at FROM deploy_window WHERE id = 1`).
		Scan(&started, &armed)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return w, nil
	case err != nil:
		return w, err
	}

	w.StartedAt = fromMillis(started)

	if armed.Valid {
		t := fromMillis(armed.Int64)
		w.ArmedAt = &t
	}

	return w, nil
}
