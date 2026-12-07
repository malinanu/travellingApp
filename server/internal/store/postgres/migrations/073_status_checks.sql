-- Performance audit (Phase 1): CHECK constraints on enum-like status columns,
-- so a misspelled status can't be written. Values are what the code writes
-- today (domain constants + store writes). Added NOT VALID: new writes are
-- checked immediately, but existing rows are not scanned, so a legacy value in
-- production can never stop the API from starting. Validate later with
--   ALTER TABLE <t> VALIDATE CONSTRAINT <name>;
-- after checking SELECT DISTINCT <col> FROM <t>.
-- NULL always passes a CHECK, so nullable columns need no extra clause.

ALTER TABLE bookings ADD CONSTRAINT bookings_status_check
    CHECK (status IN ('awaiting_payment', 'confirmed', 'cancelled', 'completed', 'no_show', 'expired')) NOT VALID;
ALTER TABLE bookings ADD CONSTRAINT bookings_type_check
    CHECK (type IN ('session', 'table', 'stay', 'rental', 'experience', 'event')) NOT VALID;
ALTER TABLE bookable_services ADD CONSTRAINT bookable_services_type_check
    CHECK (type IN ('session', 'table', 'stay', 'rental', 'experience', 'event')) NOT VALID;

ALTER TABLE offers ADD CONSTRAINT offers_status_check
    CHECK (status IN ('draft', 'scheduled', 'live', 'ending', 'ended')) NOT VALID;
-- 'void' is never written today but analytics filters on it; allowed so it stays usable.
ALTER TABLE claims ADD CONSTRAINT claims_status_check
    CHECK (status IN ('claimed', 'redeemed', 'void')) NOT VALID;

ALTER TABLE vendors ADD CONSTRAINT vendors_status_check
    CHECK (status IN ('pending', 'approved', 'rejected', 'edits', 'suspended')) NOT VALID;
ALTER TABLE vendors ADD CONSTRAINT vendors_br_cert_ocr_status_check
    CHECK (br_cert_ocr_status IN ('', 'pending', 'done', 'error')) NOT VALID;
ALTER TABLE vendors ADD CONSTRAINT vendors_br_cert_verify_status_check
    CHECK (br_cert_verify_status IN ('', 'pending', 'verified', 'invalid', 'manual_review')) NOT VALID;

ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('traveller', 'vendor', 'admin')) NOT VALID;
ALTER TABLE users ADD CONSTRAINT users_vendor_role_check
    CHECK (vendor_role IN ('', 'owner', 'manager', 'staff')) NOT VALID;
ALTER TABLE vendor_invites ADD CONSTRAINT vendor_invites_role_check
    CHECK (role IN ('staff', 'manager')) NOT VALID;
ALTER TABLE vendor_sponsorships ADD CONSTRAINT vendor_sponsorships_status_check
    CHECK (status IN ('pending', 'approved', 'rejected')) NOT VALID;

ALTER TABLE media ADD CONSTRAINT media_kind_check
    CHECK (kind IN ('image', 'video', 'doc', 'audio')) NOT VALID;
ALTER TABLE media ADD CONSTRAINT media_status_check
    CHECK (status IN ('ready')) NOT VALID;
ALTER TABLE media ADD CONSTRAINT media_thumb_status_check
    CHECK (thumb_status IN ('', 'pending', 'done', 'error')) NOT VALID;

ALTER TABLE payment_transactions ADD CONSTRAINT payment_transactions_kind_check
    CHECK (kind IN ('vendor_subscription', 'card_preapproval')) NOT VALID;
ALTER TABLE payment_transactions ADD CONSTRAINT payment_transactions_status_check
    CHECK (status IN ('succeeded', 'pending', 'cancelled', 'failed', 'chargedback', 'unknown')) NOT VALID;

ALTER TABLE link_extractions ADD CONSTRAINT link_extractions_status_check
    CHECK (status IN ('pending', 'processing', 'done', 'partial', 'failed')) NOT VALID;
ALTER TABLE guide_requests ADD CONSTRAINT guide_requests_status_check
    CHECK (status IN ('ok', 'rate_limited', 'error')) NOT VALID;
ALTER TABLE guide_messages ADD CONSTRAINT guide_messages_role_check
    CHECK (role IN ('user', 'assistant')) NOT VALID;
ALTER TABLE ai_usage_events ADD CONSTRAINT ai_usage_events_status_check
    CHECK (status IN ('ok', 'rate_limited', 'error')) NOT VALID;
ALTER TABLE ai_usage_events ADD CONSTRAINT ai_usage_events_kind_check
    CHECK (kind IN ('chat', 'embed', 'video')) NOT VALID;

ALTER TABLE phone_code_sends ADD CONSTRAINT phone_code_sends_channel_check
    CHECK (channel IN ('whatsapp', 'sms')) NOT VALID;
ALTER TABLE phone_verifications ADD CONSTRAINT phone_verifications_channel_check
    CHECK (channel IN ('whatsapp', 'sms')) NOT VALID;
