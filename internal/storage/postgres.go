package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, schemaSQL)
	return err
}

func (s *Store) EnsureUser(ctx context.Context, telegramID int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO sqlusers (telegram_id) VALUES ($1) ON CONFLICT (telegram_id) DO NOTHING`, telegramID)
	if err != nil {
		return err
	}
	return s.normalizeUser(ctx, s.pool, telegramID)
}

func (s *Store) UpsertUserProfile(ctx context.Context, telegramID int64, username, firstName, lastName string) (bool, error) {
	var inserted bool
	err := s.pool.QueryRow(ctx, `
		INSERT INTO sqlusers (telegram_id, username, first_name, last_name, last_seen_at)
		VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, ''), NOW())
		ON CONFLICT (telegram_id) DO UPDATE
		SET username = COALESCE(NULLIF($2, ''), sqlusers.username),
		    first_name = COALESCE(NULLIF($3, ''), sqlusers.first_name),
		    last_name = COALESCE(NULLIF($4, ''), sqlusers.last_name),
		    last_seen_at = NOW(),
		    updated_at = NOW()
		RETURNING (xmax = 0)
	`, telegramID, username, firstName, lastName).Scan(&inserted)
	if err != nil {
		return false, err
	}
	if err := s.normalizeUser(ctx, s.pool, telegramID); err != nil {
		return false, err
	}
	return inserted, nil
}

func (s *Store) GetUser(ctx context.Context, telegramID int64) (User, error) {
	if err := s.EnsureUser(ctx, telegramID); err != nil {
		return User{}, err
	}
	return scanUser(s.pool.QueryRow(ctx, userSelectSQL, telegramID))
}

func (s *Store) GetUsage(ctx context.Context, telegramID int64, freeLimit int) (Usage, error) {
	user, err := s.GetUser(ctx, telegramID)
	if err != nil {
		return Usage{}, err
	}
	return usageFromUser(user, freeLimit), nil
}

func (s *Store) ConsumeRequest(ctx context.Context, telegramID int64, freeLimit int) (Usage, bool, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Usage{}, false, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `INSERT INTO sqlusers (telegram_id) VALUES ($1) ON CONFLICT (telegram_id) DO NOTHING`, telegramID); err != nil {
		return Usage{}, false, err
	}
	if err := s.normalizeUser(ctx, tx, telegramID); err != nil {
		return Usage{}, false, err
	}

	user, err := scanUser(tx.QueryRow(ctx, userSelectSQL, telegramID))
	if err != nil {
		return Usage{}, false, err
	}
	if user.IsPremium {
		if _, err := tx.Exec(ctx, `
			UPDATE sqlusers
			SET total_requests = total_requests + 1,
			    updated_at = NOW()
			WHERE telegram_id = $1
		`, telegramID); err != nil {
			return Usage{}, false, err
		}
		user.TotalRequests++
		if err := tx.Commit(ctx); err != nil {
			return Usage{}, false, err
		}
		return usageFromUser(user, freeLimit), true, nil
	}
	if user.RequestsToday >= freeLimit {
		if err := tx.Commit(ctx); err != nil {
			return Usage{}, false, err
		}
		return usageFromUser(user, freeLimit), false, nil
	}

	var requestsToday int
	if err := tx.QueryRow(ctx, `
		UPDATE sqlusers
		SET requests_today = requests_today + 1,
		    total_requests = total_requests + 1,
		    updated_at = NOW()
		WHERE telegram_id = $1
		  AND requests_today < $2
		RETURNING requests_today
	`, telegramID, freeLimit).Scan(&requestsToday); errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return Usage{}, false, err
		}
		user.RequestsToday = freeLimit
		return usageFromUser(user, freeLimit), false, nil
	} else if err != nil {
		return Usage{}, false, err
	}
	user.RequestsToday = requestsToday
	user.TotalRequests++

	if err := tx.Commit(ctx); err != nil {
		return Usage{}, false, err
	}
	return usageFromUser(user, freeLimit), true, nil
}

func (s *Store) RefundRequest(ctx context.Context, telegramID int64) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE sqlusers
		SET requests_today = GREATEST(requests_today - 1, 0),
		    total_requests = GREATEST(total_requests - 1, 0),
		    updated_at = NOW()
		WHERE telegram_id = $1
		  AND is_premium = FALSE
	`, telegramID)
	return err
}

func (s *Store) ListConversationMessages(ctx context.Context, telegramID int64, limit int) ([]ConversationMessage, error) {
	if limit <= 0 {
		return nil, nil
	}
	if limit > 100 {
		limit = 100
	}
	if err := s.EnsureUser(ctx, telegramID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, telegram_id, role, content, created_at
		FROM (
			SELECT id, telegram_id, role, content, created_at
			FROM conversation_messages
			WHERE telegram_id = $1
			ORDER BY id DESC
			LIMIT $2
		) recent
		ORDER BY id ASC
	`, telegramID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var messages []ConversationMessage
	for rows.Next() {
		var message ConversationMessage
		if err := rows.Scan(&message.ID, &message.TelegramID, &message.Role, &message.Content, &message.CreatedAt); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

func (s *Store) AppendConversationExchange(ctx context.Context, telegramID int64, userText, assistantText string, keepMessages int) error {
	if keepMessages <= 0 {
		return nil
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `INSERT INTO sqlusers (telegram_id) VALUES ($1) ON CONFLICT (telegram_id) DO NOTHING`, telegramID); err != nil {
		return err
	}
	if err := s.normalizeUser(ctx, tx, telegramID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversation_messages (telegram_id, role, content)
		VALUES ($1, 'user', $2), ($1, 'assistant', $3)
	`, telegramID, userText, assistantText); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM conversation_messages
		WHERE telegram_id = $1
		  AND id NOT IN (
		  	SELECT id
		  	FROM conversation_messages
		  	WHERE telegram_id = $1
		  	ORDER BY id DESC
		  	LIMIT $2
		  )
	`, telegramID, keepMessages); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) GrantPremium(ctx context.Context, telegramID int64, days int) error {
	if days < 1 {
		return fmt.Errorf("premium days must be positive")
	}
	if err := s.EnsureUser(ctx, telegramID); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE sqlusers
		SET is_premium = TRUE,
		    premium_until = GREATEST(COALESCE(premium_until, NOW()), NOW()) + ($2::int * INTERVAL '1 day'),
		    updated_at = NOW()
		WHERE telegram_id = $1
	`, telegramID, days)
	return err
}

func (s *Store) StartTrial(ctx context.Context, telegramID int64, days int) (User, bool, error) {
	if days < 1 {
		return User{}, false, fmt.Errorf("trial days must be positive")
	}
	if err := s.EnsureUser(ctx, telegramID); err != nil {
		return User{}, false, err
	}
	var started bool
	err := s.pool.QueryRow(ctx, `
		UPDATE sqlusers
		SET trial_used = TRUE,
		    trial_until = NOW() + ($2::int * INTERVAL '1 day'),
		    is_premium = TRUE,
		    premium_until = GREATEST(COALESCE(premium_until, NOW()), NOW() + ($2::int * INTERVAL '1 day')),
		    updated_at = NOW()
		WHERE telegram_id = $1
		  AND trial_used = FALSE
		RETURNING TRUE
	`, telegramID, days).Scan(&started)
	if errors.Is(err, pgx.ErrNoRows) {
		user, getErr := s.GetUser(ctx, telegramID)
		return user, false, getErr
	}
	if err != nil {
		return User{}, false, err
	}
	user, err := s.GetUser(ctx, telegramID)
	return user, started, err
}

func (s *Store) CreatePayment(ctx context.Context, params CreatePaymentParams) error {
	if err := s.EnsureUser(ctx, params.TelegramID); err != nil {
		return err
	}
	raw := params.RawResponse
	if len(raw) == 0 || !json.Valid(raw) {
		raw = []byte(`{}`)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO payments (
			order_id, provider, provider_invoice_id, telegram_id, amount, currency,
			status, premium_days, checkout_url, raw_response
		)
		VALUES ($1, $2, $3, $4, $5::numeric, $6, 'pending', $7, $8, $9::jsonb)
		ON CONFLICT (order_id) DO NOTHING
	`, params.OrderID, params.Provider, params.ProviderInvoiceID, params.TelegramID,
		params.Amount, params.Currency, params.PremiumDays, params.CheckoutURL, string(raw))
	return err
}

func (s *Store) GetPaymentByOrderID(ctx context.Context, orderID string) (Payment, error) {
	return s.scanPayment(s.pool.QueryRow(ctx, `
		SELECT id, order_id, provider, COALESCE(provider_invoice_id, ''), telegram_id,
		       amount::text, currency, status, premium_days, COALESCE(checkout_url, ''),
		       created_at, updated_at, paid_at
		FROM payments
		WHERE order_id = $1
	`, orderID))
}

func (s *Store) MarkPaymentStatus(ctx context.Context, orderID string, status string, raw []byte) error {
	if len(raw) == 0 || !json.Valid(raw) {
		raw = []byte(`{}`)
	}
	paidExpr := "paid_at"
	if status == "paid" {
		paidExpr = "COALESCE(paid_at, NOW())"
	}
	cmd, err := s.pool.Exec(ctx, fmt.Sprintf(`
		UPDATE payments
		SET status = $2,
		    raw_response = $3::jsonb,
		    paid_at = %s,
		    updated_at = NOW()
		WHERE order_id = $1
	`, paidExpr), orderID, status, string(raw))
	if err != nil {
		return err
	}
	if cmd.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) LatestPaymentForUser(ctx context.Context, telegramID int64) (Payment, error) {
	return s.scanPayment(s.pool.QueryRow(ctx, `
		SELECT id, order_id, provider, COALESCE(provider_invoice_id, ''), telegram_id,
		       amount::text, currency, status, premium_days, COALESCE(checkout_url, ''),
		       created_at, updated_at, paid_at
		FROM payments
		WHERE telegram_id = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, telegramID))
}

func (s *Store) ListPendingPayments(ctx context.Context, limit int) ([]Payment, error) {
	if limit < 1 || limit > 50 {
		limit = 10
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, order_id, provider, COALESCE(provider_invoice_id, ''), telegram_id,
		       amount::text, currency, status, premium_days, COALESCE(checkout_url, ''),
		       created_at, updated_at, paid_at
		FROM payments
		WHERE status = 'pending'
		ORDER BY created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var payments []Payment
	for rows.Next() {
		payment, err := scanPaymentRows(rows)
		if err != nil {
			return nil, err
		}
		payments = append(payments, payment)
	}
	return payments, rows.Err()
}

func (s *Store) SearchUsers(ctx context.Context, query string, limit int) ([]User, error) {
	if limit < 1 || limit > 50 {
		limit = 10
	}
	query = strings.TrimSpace(strings.TrimPrefix(query, "@"))
	if query == "" {
		return nil, nil
	}
	var rows pgx.Rows
	var err error
	if telegramID, parseErr := strconv.ParseInt(query, 10, 64); parseErr == nil {
		rows, err = s.pool.Query(ctx, userSelectSQL+` AND telegram_id = $2 LIMIT $3`, telegramID, telegramID, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT telegram_id, username, first_name, last_name, requests_today, total_requests,
			       request_day, is_premium, premium_until, trial_used, trial_until, last_seen_at,
			       created_at, updated_at
			FROM sqlusers
			WHERE LOWER(COALESCE(username, '')) LIKE LOWER($1)
			   OR LOWER(COALESCE(first_name, '')) LIKE LOWER($1)
			   OR LOWER(COALESCE(last_name, '')) LIKE LOWER($1)
			ORDER BY last_seen_at DESC NULLS LAST, created_at DESC
			LIMIT $2
		`, "%"+query+"%", limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *Store) GetStats(ctx context.Context) (Stats, error) {
	var stats Stats
	err := s.pool.QueryRow(ctx, `
		SELECT
			COUNT(*)::int,
			COUNT(*) FILTER (WHERE is_premium = TRUE)::int,
			COUNT(*) FILTER (WHERE trial_until IS NOT NULL AND trial_until > NOW())::int,
			COALESCE(SUM(requests_today), 0)::int,
			COALESCE(SUM(total_requests), 0)::int
		FROM sqlusers
	`).Scan(&stats.TotalUsers, &stats.PremiumUsers, &stats.TrialUsers, &stats.RequestsToday, &stats.TotalRequests)
	if err != nil {
		return Stats{}, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE status = 'pending')::int,
			COUNT(*) FILTER (WHERE status = 'paid')::int
		FROM payments
	`).Scan(&stats.PendingPayments, &stats.PaidPayments)
	if err != nil {
		return Stats{}, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT currency, COALESCE(SUM(amount), 0)::text
		FROM payments
		WHERE status = 'paid'
		GROUP BY currency
		ORDER BY currency
	`)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()
	stats.RevenueByCurrency = make(map[string]string)
	for rows.Next() {
		var currency, amount string
		if err := rows.Scan(&currency, &amount); err != nil {
			return Stats{}, err
		}
		stats.RevenueByCurrency[currency] = amount
	}
	return stats, rows.Err()
}

func (s *Store) GetProviderSettings(ctx context.Context, configured map[string]bool) ([]ProviderSetting, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT provider, enabled, updated_at
		FROM provider_settings
		ORDER BY provider
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var settings []ProviderSetting
	for rows.Next() {
		var setting ProviderSetting
		if err := rows.Scan(&setting.Provider, &setting.Enabled, &setting.UpdatedAt); err != nil {
			return nil, err
		}
		setting.Configured = configured[setting.Provider]
		settings = append(settings, setting)
	}
	return settings, rows.Err()
}

func (s *Store) IsProviderEnabled(ctx context.Context, provider string) (bool, error) {
	var enabled bool
	err := s.pool.QueryRow(ctx, `SELECT enabled FROM provider_settings WHERE provider = $1`, provider).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return enabled, err
}

func (s *Store) ToggleProvider(ctx context.Context, provider string) (bool, error) {
	var enabled bool
	err := s.pool.QueryRow(ctx, `
		INSERT INTO provider_settings (provider, enabled)
		VALUES ($1, TRUE)
		ON CONFLICT (provider) DO UPDATE
		SET enabled = NOT provider_settings.enabled,
		    updated_at = NOW()
		RETURNING enabled
	`, provider).Scan(&enabled)
	return enabled, err
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (s *Store) normalizeUser(ctx context.Context, q queryRower, telegramID int64) error {
	_, err := q.Exec(ctx, `
		UPDATE sqlusers
		SET requests_today = CASE WHEN request_day < CURRENT_DATE THEN 0 ELSE requests_today END,
		    request_day = CASE WHEN request_day < CURRENT_DATE THEN CURRENT_DATE ELSE request_day END,
		    is_premium = CASE
		    	WHEN premium_until IS NOT NULL AND premium_until <= NOW() THEN FALSE
		    	ELSE is_premium
		    END,
		    updated_at = NOW()
		WHERE telegram_id = $1
		  AND (request_day < CURRENT_DATE OR (premium_until IS NOT NULL AND premium_until <= NOW() AND is_premium = TRUE))
	`, telegramID)
	return err
}

const userSelectSQL = `
	SELECT telegram_id, username, first_name, last_name, requests_today, total_requests,
	       request_day, is_premium, premium_until, trial_used, trial_until, last_seen_at,
	       created_at, updated_at
	FROM sqlusers
	WHERE telegram_id = $1
`

type scanner interface {
	Scan(dest ...any) error
}

func scanUser(row scanner) (User, error) {
	var user User
	if err := row.Scan(
		&user.TelegramID,
		&user.Username,
		&user.FirstName,
		&user.LastName,
		&user.RequestsToday,
		&user.TotalRequests,
		&user.RequestDay,
		&user.IsPremium,
		&user.PremiumUntil,
		&user.TrialUsed,
		&user.TrialUntil,
		&user.LastSeenAt,
		&user.CreatedAt,
		&user.UpdatedAt,
	); err != nil {
		return User{}, err
	}
	return user, nil
}

func usageFromUser(user User, freeLimit int) Usage {
	remaining := freeLimit - user.RequestsToday
	if remaining < 0 {
		remaining = 0
	}
	return Usage{
		IsPremium:     user.IsPremium,
		RequestsToday: user.RequestsToday,
		FreeLimit:     freeLimit,
		Remaining:     remaining,
	}
}

func (s *Store) scanPayment(row scanner) (Payment, error) {
	payment, err := scanPaymentRows(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Payment{}, ErrNotFound
	}
	if err != nil {
		return Payment{}, err
	}
	return payment, nil
}

func scanPaymentRows(row scanner) (Payment, error) {
	var payment Payment
	var paidAt sql.NullTime
	if err := row.Scan(
		&payment.ID,
		&payment.OrderID,
		&payment.Provider,
		&payment.ProviderInvoiceID,
		&payment.TelegramID,
		&payment.Amount,
		&payment.Currency,
		&payment.Status,
		&payment.PremiumDays,
		&payment.CheckoutURL,
		&payment.CreatedAt,
		&payment.UpdatedAt,
		&paidAt,
	); err != nil {
		return Payment{}, err
	}
	payment.PaidAt = paidAt
	return payment, nil
}
