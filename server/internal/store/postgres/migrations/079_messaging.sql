-- WhatsApp beside SMS (see internal/messaging).
--
-- message_sends: one row per WhatsApp or SMS message the platform sends
-- through internal/messaging, so delivery-status webhooks from Meta have a
-- row to update and the admin dashboard can show what went out. Rows older
-- than 30 days are pruned as new ones arrive. Phone verification codes are
-- still counted in phone_code_sends for the spending limits as before.
CREATE TABLE IF NOT EXISTS message_sends (
    id                  BIGSERIAL PRIMARY KEY,
    kind                TEXT NOT NULL,
    channel             TEXT NOT NULL,           -- whatsapp | sms
    provider            TEXT NOT NULL DEFAULT '', -- meta | textlk | twilio | log
    phone_key           TEXT NOT NULL,
    provider_message_id TEXT,                    -- WhatsApp wamid
    status              TEXT NOT NULL,           -- sent | delivered | read | failed
    error               TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS message_sends_created_idx ON message_sends (created_at);
CREATE UNIQUE INDEX IF NOT EXISTS message_sends_provider_msg_idx
    ON message_sends (provider_message_id) WHERE provider_message_id IS NOT NULL;

-- whatsapp_consents: Meta requires a person's opt-in before a business
-- sends them WhatsApp messages they didn't ask for, and that we honour
-- opt-outs. Keyed by phone.Key so every spelling of a number matches.
-- Codes the person requests need no row here.
CREATE TABLE IF NOT EXISTS whatsapp_consents (
    phone_key  TEXT PRIMARY KEY,
    opted_in   BOOLEAN NOT NULL,
    source     TEXT NOT NULL,                    -- app | webhook_keyword | admin
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
