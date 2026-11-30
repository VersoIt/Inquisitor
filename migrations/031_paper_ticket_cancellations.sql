CREATE TABLE paper_order_cancellations (
    ticket_id TEXT PRIMARY KEY REFERENCES paper_order_tickets(ticket_id) ON DELETE RESTRICT,
    validation_id TEXT NOT NULL REFERENCES paper_validation_records(validation_id) ON DELETE RESTRICT,
    cancelled_by TEXT NOT NULL CHECK (btrim(cancelled_by)<>'' AND cancelled_by=btrim(cancelled_by) AND octet_length(cancelled_by)<=256),
    reason TEXT NOT NULL CHECK (btrim(reason)<>'' AND reason=btrim(reason) AND octet_length(reason)<=2000),
    cancelled_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX paper_order_cancellations_validation_idx ON paper_order_cancellations(validation_id,cancelled_at,ticket_id);

CREATE FUNCTION paper_ticket_cancellation_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner_id TEXT; created TIMESTAMPTZ;
BEGIN
    IF TG_OP<>'INSERT' THEN
        RAISE EXCEPTION 'paper ticket cancellation is immutable' USING ERRCODE='23514',CONSTRAINT='paper_cancel_immutable';
    END IF;
    PERFORM 1 FROM paper_validation_records WHERE validation_id=NEW.validation_id FOR NO KEY UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'paper cancellation validation is missing' USING ERRCODE='23503'; END IF;
    SELECT validation_id,created_at INTO owner_id,created FROM paper_order_tickets WHERE ticket_id=NEW.ticket_id;
    IF NOT FOUND OR owner_id IS DISTINCT FROM NEW.validation_id OR NEW.cancelled_at<created THEN
        RAISE EXCEPTION 'paper cancellation scope or chronology differs from ticket' USING ERRCODE='23514',CONSTRAINT='paper_cancel_scope';
    END IF;
    IF EXISTS (SELECT 1 FROM paper_order_cancellations WHERE ticket_id=NEW.ticket_id) THEN RETURN NEW; END IF;
    IF EXISTS (SELECT 1 FROM paper_order_fills WHERE ticket_id=NEW.ticket_id) THEN
        RAISE EXCEPTION 'filled paper ticket cannot be cancelled' USING ERRCODE='23514',CONSTRAINT='paper_cancel_filled';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER paper_cancellation_guard_before BEFORE INSERT OR UPDATE OR DELETE ON paper_order_cancellations
    FOR EACH ROW EXECUTE FUNCTION paper_ticket_cancellation_guard();
CREATE TRIGGER paper_cancellation_revision_after AFTER INSERT ON paper_order_cancellations
    FOR EACH ROW EXECUTE FUNCTION paper_ledger_revision_advance();

CREATE FUNCTION paper_fill_cancellation_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner_id TEXT;
BEGIN
    SELECT validation_id INTO owner_id FROM paper_order_tickets WHERE ticket_id=NEW.ticket_id;
    IF NOT FOUND OR owner_id IS DISTINCT FROM NEW.validation_id THEN
        RAISE EXCEPTION 'paper fill validation differs from ticket' USING ERRCODE='23514',CONSTRAINT='paper_fill_cancel_scope';
    END IF;
    PERFORM 1 FROM paper_validation_records WHERE validation_id=NEW.validation_id FOR NO KEY UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'paper fill validation is missing' USING ERRCODE='23503'; END IF;
    IF EXISTS (SELECT 1 FROM paper_order_cancellations WHERE ticket_id=NEW.ticket_id) THEN
        RAISE EXCEPTION 'paper ticket is cancelled' USING ERRCODE='23514',CONSTRAINT='paper_fill_cancelled';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER paper_fill_cancellation_before BEFORE INSERT OR UPDATE ON paper_order_fills
    FOR EACH ROW EXECUTE FUNCTION paper_fill_cancellation_guard();

-- Preserve the existing account fence; only cancelled, unfilled tickets cease
-- to occupy pending inventory. Historical inputs/receipts are never rewritten.
CREATE OR REPLACE FUNCTION paper_run_account_fence() RETURNS trigger LANGUAGE plpgsql AS $$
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
                   LEFT JOIN paper_order_cancellations c ON c.ticket_id=t.ticket_id
                   WHERE t.validation_id=NEW.validation_id AND f.fill_id IS NULL AND c.ticket_id IS NULL)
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

DO $$
DECLARE name TEXT; scope TEXT:=current_schema();
BEGIN
    FOREACH name IN ARRAY ARRAY['paper_ticket_cancellation_guard','paper_fill_cancellation_guard','paper_run_account_fence'] LOOP
        EXECUTE format('ALTER FUNCTION %I.%I() SET search_path TO %I,pg_catalog',scope,name,scope);
    END LOOP;
END;
$$;
