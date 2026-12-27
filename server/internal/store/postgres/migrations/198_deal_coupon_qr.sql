-- 198_deal_coupon_qr.sql
-- Deals 2/8: a claimed coupon's personal QR code.
--
-- claims.code (SPOTTO-XXXX) stays as the short code staff can type in.
-- claims.token is what the coupon's QR code carries: 128 random bits, so a
-- QR can't be guessed or worked out from another one (the short code has
-- only a few million values). Codes from before this have no token and
-- keep working by their short code.

ALTER TABLE claims ADD COLUMN IF NOT EXISTS token TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS claims_token_idx ON claims (token) WHERE token IS NOT NULL;
