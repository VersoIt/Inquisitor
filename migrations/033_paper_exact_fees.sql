-- NUMERIC division can round a fractional fee even when the exact amount
-- has a finite decimal representation. Check both identities without division.
ALTER TABLE paper_order_fills
    DROP CONSTRAINT paper_order_fills_fee_math,
    ADD CONSTRAINT paper_order_fills_fee_math CHECK (fee * 10000 = notional * fee_bps);

ALTER TABLE paper_position_closes
    DROP CONSTRAINT paper_position_closes_exit_fee_math,
    ADD CONSTRAINT paper_position_closes_exit_fee_math CHECK (exit_fee * 10000 = exit_notional * exit_fee_bps);
