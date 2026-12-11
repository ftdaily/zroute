-- +goose Up
-- PostgreSQL 16+: no extensions required. All timestamps are instants (timestamptz).
CREATE TABLE api_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,
    key_prefix text NOT NULL,
    key_hash bytea UNIQUE NOT NULL CHECK (octet_length(key_hash) = 32),
    status text NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'deactivated', 'banned')),
    status_reason text,
    status_changed_at timestamptz NOT NULL DEFAULT now(),
    allowed_models text[] NOT NULL DEFAULT '{}',
    expires_at timestamptz,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
COMMENT ON COLUMN api_keys.key_hash IS 'SHA-256 digest only; never store plaintext API keys.';
COMMENT ON COLUMN api_keys.allowed_models IS 'Provider model IDs and combo names; empty means all.';

-- Enforce monotonic invalidation revisions even when callers forget to bump them.
-- +goose StatementBegin
CREATE FUNCTION zroute_api_key_revision() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    IF NEW.status IS DISTINCT FROM OLD.status THEN
        NEW.status_changed_at := now();
    END IF;
    IF ROW(NEW.key_hash, NEW.status, NEW.allowed_models, NEW.expires_at)
       IS DISTINCT FROM ROW(OLD.key_hash, OLD.status, OLD.allowed_models, OLD.expires_at) THEN
        NEW.revision := OLD.revision + 1;
    ELSE
        NEW.revision := OLD.revision;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER api_keys_revision BEFORE UPDATE ON api_keys
    FOR EACH ROW EXECUTE FUNCTION zroute_api_key_revision();

CREATE TABLE provider_connections (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Registry IDs live in contracts/registry, not in a second SQL registry.
    provider_id text NOT NULL,
    name text NOT NULL,
    auth_type text NOT NULL CHECK (auth_type IN ('api_key', 'oauth')),
    credentials_enc bytea NOT NULL,
    oauth_expires_at timestamptz,
    base_url_override text,
    status text NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'deactivated', 'banned')),
    priority integer NOT NULL DEFAULT 0,
    metadata jsonb NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(metadata) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN provider_connections.credentials_enc IS
    'Application-level AES-GCM envelope (nonce, ciphertext, tag); encryption key from environment, never SQL.';
COMMENT ON COLUMN provider_connections.metadata IS 'Non-secret provider settings only; credentials belong in credentials_enc.';
CREATE INDEX provider_connections_routing_idx ON provider_connections (provider_id, status, priority);

CREATE TABLE combos (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text UNIQUE NOT NULL,
    steps jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(steps) = 'array'),
    strategy text NOT NULL DEFAULT 'priority',
    auto_combo boolean NOT NULL DEFAULT false,
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE provider_quotas (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    connection_id uuid NOT NULL REFERENCES provider_connections(id) ON DELETE CASCADE,
    "window" text NOT NULL CHECK ("window" IN ('5h', 'daily', 'weekly', 'monthly')),
    -- NULL limit means unlimited; zero means no allowance.
    limit_requests bigint CHECK (limit_requests >= 0),
    limit_tokens bigint CHECK (limit_tokens >= 0),
    used_requests bigint NOT NULL DEFAULT 0 CHECK (used_requests >= 0),
    used_tokens bigint NOT NULL DEFAULT 0 CHECK (used_tokens >= 0),
    reset_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (connection_id, "window")
);

-- Historical IDs intentionally have no FKs: deleting config must not erase or
-- block asynchronous logs or permanent usage aggregates.
CREATE TABLE call_logs (
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now(),
    request_id text,
    api_key_id uuid,
    model_requested text,
    model_resolved text,
    provider_id text,
    connection_id uuid,
    combo_id uuid,
    status_code integer CHECK (status_code BETWEEN 100 AND 599),
    latency_ms bigint CHECK (latency_ms >= 0),
    ttft_ms bigint CHECK (ttft_ms >= 0),
    tokens_in bigint CHECK (tokens_in >= 0),
    tokens_out bigint CHECK (tokens_out >= 0),
    tokens_cached bigint CHECK (tokens_cached >= 0),
    cache_status text CHECK (cache_status IN ('hit_exact', 'hit_semantic', 'miss', 'bypass')),
    compression_outcome text CHECK (compression_outcome IN (
        'applied', 'passthrough_unsupported', 'passthrough_error', 'skipped_policy'
    )),
    compression_bytes_saved bigint CHECK (compression_bytes_saved >= 0),
    error_code text,
    request_body jsonb,
    response_body jsonb,
    PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
COMMENT ON TABLE call_logs IS 'UTC monthly hot logs. Bodies must already be redacted by Go before insertion.';
CREATE INDEX call_logs_request_id_idx ON call_logs (request_id);
CREATE INDEX call_logs_api_key_created_at_idx ON call_logs (api_key_id, created_at DESC);
CREATE INDEX call_logs_provider_created_at_idx ON call_logs (provider_id, created_at DESC);

-- Invoker rights: works without superuser/extension privileges on managed PG.
-- Serialize partition DDL in the worker; IF NOT EXISTS supports repeat calls.
-- +goose StatementBegin
CREATE FUNCTION zroute_ensure_call_logs_partition(month date) RETURNS void
LANGUAGE plpgsql
SET search_path = pg_catalog, public, pg_temp
AS $$
DECLARE
    month_start date;
    next_month date;
    partition_name text;
BEGIN
    IF month IS NULL OR NOT isfinite(month) THEN
        RAISE EXCEPTION 'month must be a finite date' USING ERRCODE = '22023';
    END IF;
    month_start := date_trunc('month', month::timestamp)::date;
    next_month := (month_start + interval '1 month')::date;
    partition_name := 'call_logs_' || to_char(month_start, 'YYYY_MM');
    EXECUTE format(
        'CREATE TABLE IF NOT EXISTS public.%I PARTITION OF public.call_logs FOR VALUES FROM (%L) TO (%L)',
        partition_name,
        to_char(month_start, 'YYYY-MM-DD') || ' 00:00:00+00',
        to_char(next_month, 'YYYY-MM-DD') || ' 00:00:00+00'
    );
END;
$$;
-- +goose StatementEnd

-- No DEFAULT partition: schedule this function ahead of every UTC month rollover.
-- +goose StatementBegin
DO $$
DECLARE
    current_month date := date_trunc('month', now() AT TIME ZONE 'UTC')::date;
BEGIN
    PERFORM zroute_ensure_call_logs_partition(current_month);
    PERFORM zroute_ensure_call_logs_partition((current_month + interval '1 month')::date);
END;
$$;
-- +goose StatementEnd

CREATE TABLE analytics_usage (
    day date NOT NULL,
    api_key_id uuid NOT NULL,
    provider_id text NOT NULL,
    model text NOT NULL,
    combo_id text NOT NULL DEFAULT '',
    requests bigint NOT NULL DEFAULT 0 CHECK (requests >= 0),
    tokens_in bigint NOT NULL DEFAULT 0 CHECK (tokens_in >= 0),
    tokens_out bigint NOT NULL DEFAULT 0 CHECK (tokens_out >= 0),
    tokens_cached bigint NOT NULL DEFAULT 0 CHECK (tokens_cached >= 0),
    cost_micros bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    PRIMARY KEY (day, api_key_id, provider_id, model, combo_id)
);
COMMENT ON TABLE analytics_usage IS 'Permanent UTC daily aggregates, independent of call_logs retention and config deletion.';
COMMENT ON COLUMN analytics_usage.combo_id IS 'Combo UUID as text; empty string for direct routing.';

CREATE TABLE archive_manifests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partition_name text UNIQUE NOT NULL,
    period_month date NOT NULL CHECK (extract(day FROM period_month) = 1),
    object_key text NOT NULL,
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    record_count bigint NOT NULL CHECK (record_count >= 0),
    bytes bigint NOT NULL CHECK (bytes >= 0),
    status text NOT NULL CHECK (status IN ('exported', 'verified', 'dropped', 'failed')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE settings (
    key text PRIMARY KEY,
    value jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Other updated_at columns are maintained explicitly by application writes.
-- +goose Down
DROP TABLE settings;
DROP TABLE archive_manifests;
DROP TABLE analytics_usage;
DROP FUNCTION zroute_ensure_call_logs_partition(date);
-- Dropping the partitioned parent also drops all its monthly partitions.
DROP TABLE call_logs;
DROP TABLE provider_quotas;
DROP TABLE combos;
DROP TABLE provider_connections;
DROP TABLE api_keys;
DROP FUNCTION zroute_api_key_revision();
