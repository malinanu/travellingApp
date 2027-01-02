-- Google's Places terms let Spotto store a place's ID but not its phone
-- number or website. Until now place_details_cache kept both for up to 30
-- days; from this release they are looked up live, only when a traveller
-- taps Call or Website (internal/http/google_contact.go), and never saved.
--
-- This takes the two keys out of the rows already cached. Nothing else in
-- a row changes (wheelchair access and price level stay until the row
-- expires as before), and vendor-entered phone numbers and websites live
-- in vendors.profile and places.data.contact, which this doesn't touch.
UPDATE place_details_cache
SET details = details - 'phone' - 'website'
WHERE details ?| ARRAY['phone', 'website'];
