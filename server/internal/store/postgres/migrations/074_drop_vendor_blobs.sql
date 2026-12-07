-- Performance Phase 1 cleanup: vendor_blobs was replaced by real queries in
-- internal/http/analytics.go and is no longer read or written.
DROP TABLE IF EXISTS vendor_blobs;
