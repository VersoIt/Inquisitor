CREATE FUNCTION holding_diagnostic_envelope_valid(payload BYTEA, run_id TEXT, settings_sha TEXT)
RETURNS BOOLEAN LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT (jsonb_typeof(report) = 'object'
        AND report->>'Version' = 'train-net-holding-walk-forward-v1'
        AND report#>>'{SourceRun,RunID}' = run_id
        AND report->>'SettingsSHA256' = settings_sha
        AND report#>>'{SourceSnapshot,version}' = 'postgres-repeatable-read-v1'
        AND report#>>'{SourceSnapshot,isolation}' = 'repeatable read'
        AND report#>'{SourceSnapshot,read_only}' = 'true'::jsonb
        AND report#>>'{ParameterStability,version}' = 'train-holding-grid-sensitivity-v1'
        AND report->'PaperTradingAllowed' = 'false'::jsonb
        AND report->'LiveTradingAllowed' = 'false'::jsonb) IS TRUE
    FROM (SELECT convert_from(payload, 'UTF8')::jsonb AS report) parsed;
$$;

CREATE TABLE research_holding_diagnostics (
    diagnostic_id TEXT PRIMARY KEY CHECK (diagnostic_id ~ '^[A-Za-z0-9_-]{8,128}$'),
    schema_version TEXT NOT NULL CHECK (schema_version = 'holding-walk-forward-diagnostic-v1'),
    source_run_id TEXT NOT NULL REFERENCES research_runs(run_id) ON UPDATE RESTRICT ON DELETE RESTRICT,
    settings_sha256 TEXT NOT NULL CHECK (settings_sha256 ~ '^[a-f0-9]{64}$'),
    report_sha256 TEXT NOT NULL CHECK (report_sha256 ~ '^[a-f0-9]{64}$'),
    report_json BYTEA NOT NULL CHECK (octet_length(report_json) BETWEEN 1 AND 134217728),
    recorded_at TIMESTAMPTZ NOT NULL CHECK (isfinite(recorded_at)),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT holding_diagnostic_hash_matches CHECK (report_sha256 = encode(sha256(report_json), 'hex')),
    CONSTRAINT holding_diagnostic_envelope_matches CHECK (holding_diagnostic_envelope_valid(report_json, source_run_id, settings_sha256))
);

CREATE INDEX research_holding_diagnostics_source_idx ON research_holding_diagnostics(source_run_id, recorded_at DESC, diagnostic_id);

CREATE FUNCTION reject_holding_diagnostic_mutation() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'holding diagnostics are append-only' USING ERRCODE='23514';
END;
$$;

CREATE TRIGGER holding_diagnostic_immutable BEFORE UPDATE OR DELETE ON research_holding_diagnostics
FOR EACH ROW EXECUTE FUNCTION reject_holding_diagnostic_mutation();
CREATE TRIGGER holding_diagnostic_no_truncate BEFORE TRUNCATE ON research_holding_diagnostics
FOR EACH STATEMENT EXECUTE FUNCTION reject_holding_diagnostic_mutation();
