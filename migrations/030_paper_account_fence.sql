ALTER TABLE paper_validation_records
    ADD COLUMN ledger_revision BIGINT NOT NULL DEFAULT 1 CHECK (ledger_revision > 0);

-- Keep admission lookup indexed rather than hashing every historical run in a
-- validation. This projection does not alter historical input JSON/checksums.
ALTER TABLE paper_signal_runs ADD COLUMN signal_id TEXT;
UPDATE paper_signal_runs SET signal_id='paper_run_'||encode(sha256(convert_to(run_id,'UTF8')),'hex');
ALTER TABLE paper_signal_runs ALTER COLUMN signal_id SET NOT NULL;
ALTER TABLE paper_signal_runs ADD CONSTRAINT paper_signal_run_signal_identity
    CHECK (signal_id='paper_run_'||encode(sha256(convert_to(run_id,'UTF8')),'hex'));
CREATE UNIQUE INDEX paper_signal_runs_signal_idx ON paper_signal_runs(signal_id);

-- Every actual ledger change advances the validation-local revision. BEFORE
-- locks serialize journal writers; AFTER triggers do not run for skipped inserts.
CREATE FUNCTION paper_ledger_write_lock() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner_id TEXT;
    revision BIGINT;
    run_input JSONB;
    run_approval TEXT;
    is_running BOOLEAN;
BEGIN
    IF TG_OP = 'DELETE' THEN owner_id := OLD.validation_id;
    ELSE owner_id := NEW.validation_id;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.validation_id IS DISTINCT FROM OLD.validation_id THEN
        RAISE EXCEPTION 'paper ledger ownership is immutable' USING ERRCODE='23514';
    END IF;
    SELECT ledger_revision,status='RUNNING' INTO revision,is_running
      FROM paper_validation_records WHERE validation_id=owner_id FOR NO KEY UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'paper ledger validation is missing' USING ERRCODE='23503'; END IF;

    IF TG_OP = 'INSERT' AND TG_TABLE_NAME = 'paper_order_tickets' THEN
        -- Exact/conflicting retry acknowledgement remains the repository's job.
        -- ON CONFLICT cannot mutate this existing row or advance its revision.
        IF EXISTS (SELECT 1 FROM paper_order_tickets WHERE ticket_id=NEW.ticket_id) THEN RETURN NEW; END IF;
        IF EXISTS (SELECT 1 FROM paper_signal_runs WHERE validation_id=owner_id) THEN
            SELECT r.input_json,r.approval_id INTO run_input,run_approval
              FROM paper_signal_runs r
              JOIN paper_signal_risk_evaluations e ON e.approval_id=r.approval_id
               AND e.signal_id=r.signal_id
              JOIN risk_decisions d ON d.decision_id=e.decision_id AND d.approved AND d.mode='PAPER'
             WHERE r.validation_id=owner_id AND r.completed_at IS NULL AND e.decision_id=NEW.decision_id
               AND NEW.ticket_id='ticket_'||e.decision_id
               AND d.intent_id=NEW.intent_id AND d.symbol=NEW.symbol AND d.side=NEW.side
               AND d.final_quantity=NEW.quantity AND d.entry_price=NEW.entry_price
               AND d.stop_loss=NEW.stop_loss AND d.take_profit=NEW.take_profit AND d.leverage=NEW.leverage
               AND d.max_loss=NEW.max_loss AND d.confidence=NEW.confidence AND d.reason=NEW.reason
               AND NEW.created_at>=r.created_at AND NEW.created_at>=d.recorded_at
               AND e.context_json#>'{Input,Account}'=r.input_json#>'{Account,Account}';
            IF NOT FOUND OR NOT is_running
               OR (run_input#>>'{Account,Revision}')::bigint IS DISTINCT FROM revision
               OR (run_input#>>'{Market,Query,Scope,Exchange}') IS DISTINCT FROM NEW.exchange
               OR (run_input#>>'{Market,Query,Scope,Category}') IS DISTINCT FROM NEW.category
               OR (run_input#>>'{Market,Query,Scope,Symbol}') IS DISTINCT FROM NEW.symbol
               OR (run_input#>>'{Market,Query,Scope,Interval}') IS DISTINCT FROM NEW.interval THEN
                RAISE EXCEPTION 'managed paper ticket requires matching current account fence and run' USING ERRCODE='23514';
            END IF;
            PERFORM 1 FROM paper_strategy_approvals
             WHERE approval_id=run_approval AND validation_id=owner_id AND revoked_at IS NULL FOR SHARE;
            IF NOT FOUND THEN RAISE EXCEPTION 'managed paper approval is unavailable' USING ERRCODE='23514'; END IF;
        END IF;
    END IF;
    IF TG_OP = 'INSERT' AND TG_TABLE_NAME = 'paper_order_fills' THEN
        IF EXISTS (SELECT 1 FROM paper_order_fills WHERE fill_id=NEW.fill_id) THEN RETURN NEW; END IF;
        IF EXISTS (SELECT 1 FROM paper_signal_runs WHERE validation_id=owner_id) THEN
            SELECT r.input_json,r.approval_id INTO run_input,run_approval
              FROM paper_signal_runs r
              JOIN paper_signal_risk_evaluations e ON e.approval_id=r.approval_id
               AND e.signal_id=r.signal_id
              JOIN paper_order_tickets t ON t.decision_id=e.decision_id AND t.validation_id=r.validation_id
             WHERE r.validation_id=owner_id AND e.decision_id=NEW.decision_id AND t.ticket_id=NEW.ticket_id
               AND r.completed_at IS NOT NULL AND r.receipt_json->>'Outcome'='TICKET_RECORDED'
               AND r.receipt_json->>'TicketID'=t.ticket_id AND r.receipt_json->>'SignalID'=e.signal_id
               AND r.receipt_json->>'DecisionID'=e.decision_id
               AND t.intent_id=NEW.intent_id AND t.exchange=NEW.exchange AND t.category=NEW.category
               AND t.symbol=NEW.symbol AND t.interval=NEW.interval AND t.side=NEW.side AND t.quantity=NEW.quantity;
            IF NOT FOUND OR NOT is_running
               OR (run_input#>>'{Account,Revision}')::bigint+1 IS DISTINCT FROM revision THEN
                RAISE EXCEPTION 'managed paper fill requires completed run and unchanged account fence' USING ERRCODE='23514';
            END IF;
            PERFORM 1 FROM paper_strategy_approvals
             WHERE approval_id=run_approval AND validation_id=owner_id AND revoked_at IS NULL FOR SHARE;
            IF NOT FOUND THEN RAISE EXCEPTION 'managed paper approval is unavailable' USING ERRCODE='23514'; END IF;
        END IF;
    END IF;
    IF TG_OP = 'INSERT' AND TG_TABLE_NAME = 'paper_validation_trades'
       AND EXISTS (SELECT 1 FROM paper_signal_runs WHERE validation_id=owner_id) THEN
        IF NOT EXISTS (SELECT 1 FROM paper_validation_trades WHERE validation_id=owner_id AND trade_id=NEW.trade_id) THEN
            RAISE EXCEPTION 'managed paper validation cannot accept legacy simulation trades' USING ERRCODE='23514';
        END IF;
    END IF;
    IF TG_OP='DELETE' THEN RETURN OLD; ELSE RETURN NEW; END IF;
END;
$$;

CREATE FUNCTION paper_ledger_revision_advance() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN RETURN NEW; END IF;
    IF TG_OP='DELETE' THEN
        UPDATE paper_validation_records SET ledger_revision=ledger_revision+1 WHERE validation_id=OLD.validation_id;
        RETURN OLD;
    END IF;
    UPDATE paper_validation_records SET ledger_revision=ledger_revision+1 WHERE validation_id=NEW.validation_id;
    RETURN NEW;
END;
$$;

CREATE FUNCTION paper_validation_revision_advance() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.ledger_revision < OLD.ledger_revision THEN
        RAISE EXCEPTION 'paper ledger revision cannot decrease' USING ERRCODE='23514';
    END IF;
    IF ROW(NEW.run_id,NEW.status,NEW.status_reason,NEW.mode,NEW.initial_balance,NEW.minimum_days,
           NEW.reasons_json,NEW.planned_at,NEW.started_at,NEW.completed_at,NEW.cancelled_at)
       IS DISTINCT FROM
       ROW(OLD.run_id,OLD.status,OLD.status_reason,OLD.mode,OLD.initial_balance,OLD.minimum_days,
           OLD.reasons_json,OLD.planned_at,OLD.started_at,OLD.completed_at,OLD.cancelled_at) THEN
        NEW.ledger_revision := GREATEST(NEW.ledger_revision,OLD.ledger_revision)+1;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER paper_validation_revision_before BEFORE UPDATE ON paper_validation_records
    FOR EACH ROW EXECUTE FUNCTION paper_validation_revision_advance();

CREATE FUNCTION paper_run_account_fence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE revision BIGINT; is_running BOOLEAN;
BEGIN
    NEW.signal_id := 'paper_run_'||encode(sha256(convert_to(NEW.run_id,'UTF8')),'hex');
    IF EXISTS (SELECT 1 FROM paper_signal_runs WHERE run_id=NEW.run_id) THEN RETURN NEW; END IF;
    SELECT ledger_revision,status='RUNNING' INTO revision,is_running
      FROM paper_validation_records WHERE validation_id=NEW.validation_id FOR NO KEY UPDATE;
    IF NOT FOUND OR NOT is_running OR (NEW.input_json#>>'{Account,Revision}')::bigint IS DISTINCT FROM revision THEN
        RAISE EXCEPTION 'paper run requires a current revisioned account snapshot' USING ERRCODE='23514';
    END IF;
    IF EXISTS (SELECT 1 FROM paper_validation_trades WHERE validation_id=NEW.validation_id)
       OR EXISTS (SELECT 1 FROM paper_order_tickets t LEFT JOIN paper_order_fills f ON f.ticket_id=t.ticket_id
                   WHERE t.validation_id=NEW.validation_id AND f.fill_id IS NULL)
       OR EXISTS (SELECT 1 FROM paper_order_fills f LEFT JOIN paper_open_positions p ON p.fill_id=f.fill_id
                   WHERE f.validation_id=NEW.validation_id AND p.position_id IS NULL)
       OR EXISTS (SELECT 1 FROM paper_open_positions p LEFT JOIN paper_position_closes c ON c.position_id=p.position_id
                   WHERE p.validation_id=NEW.validation_id AND c.close_id IS NULL)
       OR EXISTS (SELECT 1 FROM paper_position_closes c LEFT JOIN paper_equity_events e ON e.close_id=c.close_id
                   WHERE c.validation_id=NEW.validation_id AND e.event_id IS NULL) THEN
        RAISE EXCEPTION 'paper run requires flat reconciled inventory' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER paper_run_account_fence_before BEFORE INSERT ON paper_signal_runs
    FOR EACH ROW EXECUTE FUNCTION paper_run_account_fence();

DO $$
DECLARE name TEXT; scope TEXT := current_schema();
BEGIN
    -- Bind trigger functions to their installation schema, not a writer's path.
    FOREACH name IN ARRAY ARRAY['paper_ledger_write_lock','paper_ledger_revision_advance',
                                'paper_validation_revision_advance','paper_run_account_fence'] LOOP
        EXECUTE format('ALTER FUNCTION %I.%I() SET search_path TO %I,pg_catalog',scope,name,scope);
    END LOOP;
    FOREACH name IN ARRAY ARRAY['paper_order_tickets','paper_order_fills','paper_open_positions',
                                'paper_position_closes','paper_equity_events','paper_validation_trades'] LOOP
        EXECUTE format('CREATE TRIGGER paper_ledger_lock_before BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION paper_ledger_write_lock()',name);
        EXECUTE format('CREATE TRIGGER paper_ledger_revision_after AFTER INSERT OR UPDATE OR DELETE ON %I FOR EACH ROW EXECUTE FUNCTION paper_ledger_revision_advance()',name);
    END LOOP;
END;
$$;
