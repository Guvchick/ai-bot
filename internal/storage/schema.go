package storage

const schemaSQL = `
CREATE TABLE IF NOT EXISTS sqlusers (
	telegram_id BIGINT PRIMARY KEY,
	username TEXT,
	first_name TEXT,
	last_name TEXT,
	requests_today INTEGER NOT NULL DEFAULT 0 CHECK (requests_today >= 0),
	total_requests INTEGER NOT NULL DEFAULT 0 CHECK (total_requests >= 0),
	request_day DATE NOT NULL DEFAULT CURRENT_DATE,
	is_premium BOOLEAN NOT NULL DEFAULT FALSE,
	premium_until TIMESTAMPTZ,
	trial_used BOOLEAN NOT NULL DEFAULT FALSE,
	trial_until TIMESTAMPTZ,
	last_seen_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS username TEXT;
ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS first_name TEXT;
ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS last_name TEXT;
ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS total_requests INTEGER NOT NULL DEFAULT 0 CHECK (total_requests >= 0);
ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS trial_used BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS trial_until TIMESTAMPTZ;
ALTER TABLE sqlusers ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS payments (
	id BIGSERIAL PRIMARY KEY,
	order_id TEXT NOT NULL UNIQUE,
	provider TEXT NOT NULL,
	provider_invoice_id TEXT,
	telegram_id BIGINT NOT NULL REFERENCES sqlusers(telegram_id) ON DELETE CASCADE,
	amount NUMERIC(12, 2) NOT NULL,
	currency TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending',
	premium_days INTEGER NOT NULL CHECK (premium_days > 0),
	checkout_url TEXT,
	raw_response JSONB NOT NULL DEFAULT '{}'::jsonb,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	paid_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS payments_telegram_id_idx ON payments (telegram_id);
CREATE INDEX IF NOT EXISTS payments_status_idx ON payments (status);
CREATE INDEX IF NOT EXISTS sqlusers_premium_idx ON sqlusers (is_premium, premium_until);
CREATE INDEX IF NOT EXISTS sqlusers_username_idx ON sqlusers (LOWER(username));

CREATE TABLE IF NOT EXISTS conversation_messages (
	id BIGSERIAL PRIMARY KEY,
	telegram_id BIGINT NOT NULL REFERENCES sqlusers(telegram_id) ON DELETE CASCADE,
	role TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
	content TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS conversation_messages_user_idx ON conversation_messages (telegram_id, id DESC);

CREATE TABLE IF NOT EXISTS provider_settings (
	provider TEXT PRIMARY KEY,
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO provider_settings (provider, enabled)
VALUES ('stars', TRUE), ('pally', TRUE), ('heleket', TRUE), ('cryptobot', TRUE)
ON CONFLICT (provider) DO NOTHING;

CREATE TABLE IF NOT EXISTS app_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS backups (
	id BIGSERIAL PRIMARY KEY,
	label TEXT NOT NULL,
	created_by BIGINT NOT NULL,
	snapshot JSONB NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`
