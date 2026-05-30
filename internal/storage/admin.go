package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Store) GetSetting(ctx context.Context, key, fallback string) (string, error) {
	var value string
	err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, key).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	return value, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value)
		VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE
		SET value = EXCLUDED.value,
		    updated_at = NOW()
	`, key, value)
	return err
}

func (s *Store) CreateBackup(ctx context.Context, createdBy int64, label string) (Backup, error) {
	if label == "" {
		label = "manual-" + time.Now().Format("20060102-150405")
	}
	var backup Backup
	err := s.pool.QueryRow(ctx, `
		WITH snapshot AS (
			SELECT jsonb_build_object(
				'version', 1,
				'created_at', NOW(),
				'sqlusers', COALESCE((SELECT jsonb_agg(to_jsonb(u)) FROM sqlusers u), '[]'::jsonb),
				'conversation_messages', COALESCE((SELECT jsonb_agg(to_jsonb(cm)) FROM conversation_messages cm), '[]'::jsonb),
				'payments', COALESCE((SELECT jsonb_agg(to_jsonb(p)) FROM payments p), '[]'::jsonb),
				'provider_settings', COALESCE((SELECT jsonb_agg(to_jsonb(ps)) FROM provider_settings ps), '[]'::jsonb),
				'app_settings', COALESCE((SELECT jsonb_agg(to_jsonb(a)) FROM app_settings a), '[]'::jsonb)
			) AS body
		)
		INSERT INTO backups (label, created_by, snapshot)
		SELECT $1, $2, body FROM snapshot
		RETURNING id, label, created_by, created_at
	`, label, createdBy).Scan(&backup.ID, &backup.Label, &backup.CreatedBy, &backup.CreatedAt)
	if err != nil {
		return Backup{}, err
	}
	return backup, nil
}

func (s *Store) ListBackups(ctx context.Context, limit int) ([]Backup, error) {
	if limit < 1 || limit > 50 {
		limit = 10
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, label, created_by, created_at
		FROM backups
		ORDER BY created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var backups []Backup
	for rows.Next() {
		var backup Backup
		if err := rows.Scan(&backup.ID, &backup.Label, &backup.CreatedBy, &backup.CreatedAt); err != nil {
			return nil, err
		}
		backups = append(backups, backup)
	}
	return backups, rows.Err()
}

func (s *Store) RestoreBackup(ctx context.Context, backupID int64) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT TRUE FROM backups WHERE id = $1`, backupID).Scan(&exists); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		WITH data AS (SELECT snapshot FROM backups WHERE id = $1)
		INSERT INTO sqlusers (
			telegram_id, username, first_name, last_name, requests_today, total_requests,
			request_day, is_premium, premium_until, trial_used, trial_until, last_seen_at,
			created_at, updated_at
		)
		SELECT telegram_id, username, first_name, last_name,
		       COALESCE(requests_today, 0), COALESCE(total_requests, 0),
		       COALESCE(request_day, CURRENT_DATE), COALESCE(is_premium, FALSE),
		       premium_until, COALESCE(trial_used, FALSE), trial_until, last_seen_at,
		       COALESCE(created_at, NOW()), COALESCE(updated_at, NOW())
		FROM data, jsonb_to_recordset(data.snapshot->'sqlusers') AS x(
			telegram_id BIGINT,
			username TEXT,
			first_name TEXT,
			last_name TEXT,
			requests_today INTEGER,
			total_requests INTEGER,
			request_day DATE,
			is_premium BOOLEAN,
			premium_until TIMESTAMPTZ,
			trial_used BOOLEAN,
			trial_until TIMESTAMPTZ,
			last_seen_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ,
			updated_at TIMESTAMPTZ
		)
		ON CONFLICT (telegram_id) DO UPDATE
		SET username = EXCLUDED.username,
		    first_name = EXCLUDED.first_name,
		    last_name = EXCLUDED.last_name,
		    requests_today = EXCLUDED.requests_today,
		    total_requests = EXCLUDED.total_requests,
		    request_day = EXCLUDED.request_day,
		    is_premium = EXCLUDED.is_premium,
		    premium_until = EXCLUDED.premium_until,
		    trial_used = EXCLUDED.trial_used,
		    trial_until = EXCLUDED.trial_until,
		    last_seen_at = EXCLUDED.last_seen_at,
		    updated_at = NOW()
	`, backupID); err != nil {
		return fmt.Errorf("restore users: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		WITH data AS (SELECT snapshot FROM backups WHERE id = $1)
		INSERT INTO conversation_messages (id, telegram_id, role, content, created_at)
		SELECT id, telegram_id, role, content, COALESCE(created_at, NOW())
		FROM data, jsonb_to_recordset(COALESCE(data.snapshot->'conversation_messages', '[]'::jsonb)) AS x(
			id BIGINT,
			telegram_id BIGINT,
			role TEXT,
			content TEXT,
			created_at TIMESTAMPTZ
		)
		ON CONFLICT (id) DO UPDATE
		SET telegram_id = EXCLUDED.telegram_id,
		    role = EXCLUDED.role,
		    content = EXCLUDED.content,
		    created_at = EXCLUDED.created_at
	`, backupID); err != nil {
		return fmt.Errorf("restore conversation messages: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		SELECT setval(
			pg_get_serial_sequence('conversation_messages', 'id'),
			GREATEST(COALESCE((SELECT MAX(id) FROM conversation_messages), 1), 1),
			TRUE
		)
	`); err != nil {
		return fmt.Errorf("restore conversation messages sequence: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		WITH data AS (SELECT snapshot FROM backups WHERE id = $1)
		INSERT INTO payments (
			order_id, provider, provider_invoice_id, telegram_id, amount, currency,
			status, premium_days, checkout_url, raw_response, created_at, updated_at, paid_at
		)
		SELECT order_id, provider, provider_invoice_id, telegram_id, amount, currency,
		       COALESCE(status, 'pending'), COALESCE(premium_days, 30), checkout_url,
		       COALESCE(raw_response, '{}'::jsonb),
		       COALESCE(created_at, NOW()), COALESCE(updated_at, NOW()), paid_at
		FROM data, jsonb_to_recordset(data.snapshot->'payments') AS x(
			order_id TEXT,
			provider TEXT,
			provider_invoice_id TEXT,
			telegram_id BIGINT,
			amount NUMERIC,
			currency TEXT,
			status TEXT,
			premium_days INTEGER,
			checkout_url TEXT,
			raw_response JSONB,
			created_at TIMESTAMPTZ,
			updated_at TIMESTAMPTZ,
			paid_at TIMESTAMPTZ
		)
		ON CONFLICT (order_id) DO UPDATE
		SET provider = EXCLUDED.provider,
		    provider_invoice_id = EXCLUDED.provider_invoice_id,
		    telegram_id = EXCLUDED.telegram_id,
		    amount = EXCLUDED.amount,
		    currency = EXCLUDED.currency,
		    status = EXCLUDED.status,
		    premium_days = EXCLUDED.premium_days,
		    checkout_url = EXCLUDED.checkout_url,
		    raw_response = EXCLUDED.raw_response,
		    paid_at = EXCLUDED.paid_at,
		    updated_at = NOW()
	`, backupID); err != nil {
		return fmt.Errorf("restore payments: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		WITH data AS (SELECT snapshot FROM backups WHERE id = $1)
		INSERT INTO provider_settings (provider, enabled, updated_at)
		SELECT provider, enabled, COALESCE(updated_at, NOW())
		FROM data, jsonb_to_recordset(data.snapshot->'provider_settings') AS x(
			provider TEXT,
			enabled BOOLEAN,
			updated_at TIMESTAMPTZ
		)
		ON CONFLICT (provider) DO UPDATE
		SET enabled = EXCLUDED.enabled,
		    updated_at = NOW()
	`, backupID); err != nil {
		return fmt.Errorf("restore provider settings: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		WITH data AS (SELECT snapshot FROM backups WHERE id = $1)
		INSERT INTO app_settings (key, value, updated_at)
		SELECT key, value, COALESCE(updated_at, NOW())
		FROM data, jsonb_to_recordset(data.snapshot->'app_settings') AS x(
			key TEXT,
			value TEXT,
			updated_at TIMESTAMPTZ
		)
		ON CONFLICT (key) DO UPDATE
		SET value = EXCLUDED.value,
		    updated_at = NOW()
	`, backupID); err != nil {
		return fmt.Errorf("restore app settings: %w", err)
	}

	return tx.Commit(ctx)
}

func (s *Store) ManualActivatePayment(ctx context.Context, orderID string, adminID int64) (Payment, error) {
	payment, err := s.GetPaymentByOrderID(ctx, orderID)
	if err != nil {
		return Payment{}, err
	}
	if payment.Status == "paid" {
		return payment, nil
	}
	raw := []byte(fmt.Sprintf(`{"source":"manual_admin","admin_id":%d}`, adminID))
	if err := s.MarkPaymentStatus(ctx, orderID, "paid", raw); err != nil {
		return Payment{}, err
	}
	if err := s.GrantPremium(ctx, payment.TelegramID, payment.PremiumDays); err != nil {
		return Payment{}, err
	}
	payment.Status = "paid"
	payment.PaidAt = sql.NullTime{Time: time.Now(), Valid: true}
	return payment, nil
}
