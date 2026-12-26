-- PDF documents (E11): booking receipts, purchase receipts, subscription
-- invoices, refund notes and payout remittance statements.
--
-- A document is issued once per source record (a booking, a purchase, a
-- PayHere plan payment, a refund, a payout) and keeps its number for good.
-- Numbers run in sequence per type with no gaps: document_counters is
-- bumped in the same transaction that inserts the document, so a rolled
-- back insert gives its number back.
--
-- content holds everything printed on the document, frozen when it was
-- issued (seller details, amounts, names), so re-rendering always gives
-- the same PDF. The rendered file is stored once in object storage
-- (pdf_object_key) the first time it is downloaded.
--
-- user_id / vendor_id say who may download it from the app or the vendor
-- portal. Like bookings, they are plain ids without a foreign key, so the
-- financial record outlives a deleted account.
CREATE TABLE IF NOT EXISTS document_counters (
    doc_type    TEXT PRIMARY KEY,
    last_number BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS documents (
    id             TEXT PRIMARY KEY,
    doc_type       TEXT NOT NULL CHECK (doc_type IN
                       ('booking_receipt', 'purchase_receipt', 'subscription_invoice', 'refund_note', 'payout_statement')),
    seq            BIGINT NOT NULL,
    number         TEXT NOT NULL,
    source_id      TEXT NOT NULL,
    user_id        TEXT,
    vendor_id      TEXT,
    title          TEXT NOT NULL DEFAULT '',
    amount_minor   BIGINT NOT NULL DEFAULT 0,
    currency       TEXT NOT NULL DEFAULT 'LKR',
    content        JSONB NOT NULL,
    pdf_object_key TEXT NOT NULL DEFAULT '',
    pdf_size       INT NOT NULL DEFAULT 0,
    stored_at      TIMESTAMPTZ,
    issued_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (doc_type, source_id),
    UNIQUE (doc_type, seq),
    UNIQUE (number)
);
CREATE INDEX IF NOT EXISTS documents_user_idx ON documents (user_id, issued_at DESC) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS documents_vendor_idx ON documents (vendor_id, issued_at DESC) WHERE vendor_id IS NOT NULL;
