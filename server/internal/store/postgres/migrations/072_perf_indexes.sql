-- Performance audit (Phase 1): indexes for hot queries that had none.
-- Each index names the query it serves. Expression indexes match the exact
-- expressions the store uses (lower(email), upper(code)), and are deliberately
-- NOT unique so the migration can't fail on legacy case-duplicate rows.
-- Tables are still small, so a plain CREATE INDEX inside the migration
-- transaction is fine; switch to CONCURRENTLY (outside a tx) once tables grow.

-- Login / OAuth / signup: UserByEmail → lower(email)=lower($1).
CREATE INDEX IF NOT EXISTS users_email_lower_idx ON users (lower(email));
-- Vendor team lists and imported-vendor checks: users.vendor_id.
CREATE INDEX IF NOT EXISTS users_vendor_idx ON users (vendor_id, created_at) WHERE vendor_id IS NOT NULL;

-- QR redeem (ClaimByCode) and vendor check-in (BookingByCode): upper(code)=upper($1).
CREATE INDEX IF NOT EXISTS claims_code_upper_idx ON claims (upper(code));
CREATE INDEX IF NOT EXISTS bookings_code_upper_idx ON bookings (upper(code));

-- Traveller claims (newest first) and vendor analytics by claim date.
DROP INDEX IF EXISTS claims_traveller_idx;
CREATE INDEX IF NOT EXISTS claims_traveller_idx ON claims (traveller_id, claimed_at DESC);
CREATE INDEX IF NOT EXISTS claims_vendor_claimed_idx ON claims (vendor_id, claimed_at);

-- Vendor offers list, scheduler and analytics; the expiry scheduler loop.
CREATE INDEX IF NOT EXISTS offers_vendor_status_idx ON offers (vendor_id, status);
CREATE INDEX IF NOT EXISTS offers_expiring_idx ON offers (ends_at)
    WHERE status IN ('live', 'ending') AND ends_at IS NOT NULL;

-- Thumbnail worker (runs every tick) and /media/confirm by object key.
CREATE INDEX IF NOT EXISTS media_thumb_pending_idx ON media (created_at)
    WHERE kind = 'image' AND status = 'ready' AND thumb_status = 'pending';
CREATE INDEX IF NOT EXISTS media_object_key_idx ON media (object_key);

-- Traveller saved places, plus the foreign keys deletes cascade through.
CREATE INDEX IF NOT EXISTS saved_places_user_created_idx ON saved_places (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS saved_places_place_idx ON saved_places (place_id) WHERE place_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS saved_places_geo_idx ON saved_places (geo_place_id) WHERE geo_place_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS saved_places_source_link_idx ON saved_places (source_link_id) WHERE source_link_id IS NOT NULL;

-- Reviews by traveller; vendor reviews sorted newest first.
CREATE INDEX IF NOT EXISTS reviews_traveller_idx ON reviews (traveller_id, created_at DESC);
DROP INDEX IF EXISTS reviews_vendor_idx;
CREATE INDEX IF NOT EXISTS reviews_vendor_idx ON reviews (vendor_id, created_at DESC);

-- Traveller vibe check-in history.
CREATE INDEX IF NOT EXISTS vibe_checkins_traveller_idx ON vibe_checkins (traveller_id, created_at DESC);

-- Vendor notifications list.
CREATE INDEX IF NOT EXISTS vendor_notifications_vendor_idx ON vendor_notifications (vendor_id, id);

-- Finance: payout line counts, vendor ledger, refunds, payment events, reports.
CREATE INDEX IF NOT EXISTS ledger_entries_payout_idx ON ledger_entries (payout_id) WHERE payout_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS ledger_entries_vendor_created_idx ON ledger_entries (vendor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ledger_entries_created_idx ON ledger_entries (created_at DESC);
CREATE INDEX IF NOT EXISTS refunds_booking_idx ON refunds (booking_id, created_at);
CREATE INDEX IF NOT EXISTS refunds_payment_idx ON refunds (payment_id) WHERE payment_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS payment_events_received_idx ON payment_events (received_at DESC);
CREATE INDEX IF NOT EXISTS payment_events_payment_idx ON payment_events (payment_id) WHERE payment_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS bookings_created_idx ON bookings (created_at);
CREATE INDEX IF NOT EXISTS bookings_vendor_created_idx ON bookings (vendor_id, created_at);

-- Every presign cleans up the uploader's expired rows.
CREATE INDEX IF NOT EXISTS pending_uploads_user_idx ON pending_uploads (uploaded_by, expires_at);

-- Background workers that scan for work every tick.
CREATE INDEX IF NOT EXISTS vendors_br_ocr_pending_idx ON vendors (id) WHERE br_cert_ocr_status = 'pending';
CREATE INDEX IF NOT EXISTS vendors_br_verify_pending_idx ON vendors (id) WHERE br_cert_verify_status = 'pending';
CREATE INDEX IF NOT EXISTS link_extractions_processing_idx ON link_extractions (updated_at) WHERE status = 'processing';
-- (embedding_vec only exists where pgvector is installed, so only embedding is indexed here.)
CREATE INDEX IF NOT EXISTS places_embedding_todo_idx ON places (id) WHERE embedding IS NULL;

-- Ads daily cleanup and campaign foreign keys.
CREATE INDEX IF NOT EXISTS ad_serves_day_idx ON ad_serves (day);
CREATE INDEX IF NOT EXISTS ad_serves_campaign_idx ON ad_serves (campaign_id);
CREATE INDEX IF NOT EXISTS ad_hides_campaign_idx ON ad_hides (campaign_id);
CREATE INDEX IF NOT EXISTS ad_campaigns_offer_idx ON ad_campaigns (offer_id) WHERE offer_id IS NOT NULL;

-- Vendor quest stats; per-user AI usage stats.
CREATE INDEX IF NOT EXISTS quest_claims_vendor_date_idx ON quest_claims (vendor_id, date);
CREATE INDEX IF NOT EXISTS quest_claims_date_idx ON quest_claims (date);
CREATE INDEX IF NOT EXISTS guide_requests_traveller_idx ON guide_requests (traveller_id, created_at DESC);

-- Text search: trigram indexes so ILIKE '%x%' on the raw column can use an index
-- (the existing lower(...) trigram indexes only serve lower(col) LIKE queries).
CREATE INDEX IF NOT EXISTS places_name_trgm_raw_idx ON places USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS content_items_title_raw_trgm_idx ON content_items USING gin (title gin_trgm_ops);
CREATE INDEX IF NOT EXISTS content_items_summary_trgm_idx ON content_items USING gin (summary gin_trgm_ops);
CREATE INDEX IF NOT EXISTS content_items_summary_lower_trgm_idx ON content_items USING gin (lower(summary) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS content_transcripts_text_trgm_idx ON content_transcripts USING gin (text gin_trgm_ops) WHERE status = 'done';
CREATE INDEX IF NOT EXISTS vendors_name_trgm_idx ON vendors USING gin (name gin_trgm_ops);

-- Content: place filter (place_ids @> ...) and the published feed with no type filter.
CREATE INDEX IF NOT EXISTS content_items_place_ids_gin ON content_items USING gin (place_ids jsonb_path_ops);
CREATE INDEX IF NOT EXISTS content_items_published_idx ON content_items (published_at DESC, id) WHERE status = 'published';

-- Unindexed foreign keys (only matter when the parent row is deleted).
CREATE INDEX IF NOT EXISTS place_events_user_idx ON place_events (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS payment_transactions_order_idx ON payment_transactions (order_id);
CREATE INDEX IF NOT EXISTS payment_orders_user_idx ON payment_orders (user_id);
CREATE INDEX IF NOT EXISTS content_unlocks_content_idx ON content_unlocks (content_id);
CREATE INDEX IF NOT EXISTS geo_place_queries_geo_place_idx ON geo_place_queries (geo_place_id);
CREATE INDEX IF NOT EXISTS support_tickets_user_idx ON support_tickets (user_id);
CREATE INDEX IF NOT EXISTS content_reports_reporter_idx ON content_reports (reporter_id);
CREATE INDEX IF NOT EXISTS daily_quests_vendor_idx ON daily_quests (vendor_id);
CREATE INDEX IF NOT EXISTS daily_quests_sponsorship_idx ON daily_quests (sponsorship_id);
CREATE INDEX IF NOT EXISTS content_items_region_idx ON content_items (region_id);
CREATE INDEX IF NOT EXISTS users_admin_group_idx ON users (admin_group_id) WHERE admin_group_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS vendor_invites_created_by_idx ON vendor_invites (created_by);
