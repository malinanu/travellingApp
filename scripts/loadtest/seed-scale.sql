-- Scales a gendata database up to load-test size by cloning its rows.
-- Run on a THROWAWAY database only (never production):
--   go run ./cmd/gendata            (APP_ENV=development, small realistic base)
--   psql "$DATABASE_URL" -v users=100000 -v vendors=2000 -v spots=20000 \
--        -v reviews=300000 -v events=2000000 -f scripts/loadtest/seed-scale.sql
-- Every clone keeps the template row's columns (so new columns added by
-- later migrations are copied too) and only rewrites ids, links, names and
-- coordinates. Cloned ids start with lt_ so they're easy to spot.
\set ON_ERROR_STOP on
\if :{?users}   \else \set users 100000 \endif
\if :{?vendors} \else \set vendors 2000 \endif
\if :{?spots}   \else \set spots 20000 \endif
\if :{?reviews} \else \set reviews 300000 \endif
\if :{?events}  \else \set events 2000000 \endif
\if :{?claims}  \else \set claims 200000 \endif

SET synchronous_commit = off;
SELECT set_config('lt.users', :'users', false), set_config('lt.vendors', :'vendors', false),
       set_config('lt.spots', :'spots', false);

-- lt_clone copies n rows into tbl, cycling through the rows that src_where
-- picks as templates. overrides maps a column to an SQL expression over the
-- template row t and the clone number g (1..n).
CREATE OR REPLACE FUNCTION pg_temp.lt_clone(tbl text, src_where text, n bigint, overrides jsonb)
RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE cols text; exprs text; c record; done bigint;
BEGIN
  overrides := replace(replace(replace(overrides::text,
    '{users}', current_setting('lt.users')), '{vendors}', current_setting('lt.vendors')),
    '{spots}', current_setting('lt.spots'))::jsonb;
  SELECT string_agg(quote_ident(column_name), ', ' ORDER BY ordinal_position),
         string_agg(COALESCE(overrides->>column_name, 't.' || quote_ident(column_name)), ', ' ORDER BY ordinal_position)
    INTO cols, exprs
    FROM information_schema.columns
   WHERE table_schema = 'public' AND table_name = tbl
     AND is_generated = 'NEVER' AND (column_default IS NULL OR column_default NOT LIKE 'nextval%' OR overrides ? column_name);
  EXECUTE format(
    'INSERT INTO %I (%s) SELECT %s FROM generate_series(1, %s) g
       JOIN (SELECT s.*, (row_number() OVER (ORDER BY 1) - 1) AS lt_rn FROM %I s WHERE %s) t
         ON t.lt_rn = (g %% (SELECT count(*) FROM %I s WHERE %s))',
    tbl, cols, exprs, n, tbl, src_where, tbl, src_where);
  GET DIAGNOSTICS done = ROW_COUNT;
  RETURN done;
END $$;

-- Region centres (real towns) the clones are spread around.
CREATE TEMP TABLE lt_regions AS
SELECT row_number() OVER () - 1 AS i, lat, lng FROM (VALUES
  (6.9271,79.8612),(7.2083,79.8358),(7.2906,80.6337),(7.9570,80.7603),(6.8667,81.0466),(6.9497,80.7891),
  (6.0535,80.2210),(5.9724,80.4292),(5.9483,80.4589),(6.8404,81.8360),(8.5874,81.2152),(9.6615,80.0255)) v(lat,lng);

\echo vendors
SELECT pg_temp.lt_clone('vendors', 'id NOT LIKE ''lt\_%''', :vendors, jsonb_build_object(
  'id', '''lt_v_'' || g',
  'name', 't.name || '' '' || g',
  'status', 'CASE WHEN g % 10 = 0 THEN ''pending'' ELSE ''approved'' END',
  'google_place_id', 'NULL',
  'lat', '(SELECT lat FROM lt_regions WHERE i = g % 12) + (random() - 0.5) * 0.3',
  'lng', '(SELECT lng FROM lt_regions WHERE i = g % 12) + (random() - 0.5) * 0.3'));

\echo users
SELECT pg_temp.lt_clone('users', 'role = ''traveller'' AND id NOT LIKE ''lt\_%''', :users, jsonb_build_object(
  'id', '''lt_u_'' || g',
  'email', '''lt'' || g || ''@load.test''',
  'name', '''Load Traveller '' || g',
  'google_id', 'NULL', 'apple_id', 'NULL',
  'lat', '(SELECT lat FROM lt_regions WHERE i = g % 12) + (random() - 0.5) * 0.3',
  'lng', '(SELECT lng FROM lt_regions WHERE i = g % 12) + (random() - 0.5) * 0.3',
  'created_at', 'now() - (random() * interval ''180 days'')'));

SELECT pg_temp.lt_clone('users', 'role = ''vendor'' AND id NOT LIKE ''lt\_%''', :vendors, jsonb_build_object(
  'id', '''lt_vu_'' || g',
  'email', '''ltv'' || g || ''@load.test''',
  'vendor_id', '''lt_v_'' || g',
  'google_id', 'NULL', 'apple_id', 'NULL'));

\echo spots
-- One listed place per vendor (place id = vendor id, as the app does), the
-- rest standalone points of interest.
SELECT pg_temp.lt_clone('places', 'vendor_id IS NOT NULL AND id NOT LIKE ''lt\_%''', :vendors, jsonb_build_object(
  'id', '''lt_v_'' || g', 'vendor_id', '''lt_v_'' || g',
  'name', 't.name || '' '' || g',
  'data', 'jsonb_set(jsonb_set(t.data, ''{lat}'', to_jsonb((SELECT lat FROM vendors WHERE id = ''lt_v_'' || g))), ''{lng}'', to_jsonb((SELECT lng FROM vendors WHERE id = ''lt_v_'' || g)))',
  'merged_into', 'NULL', 'hidden_at', 'NULL'));
SELECT pg_temp.lt_clone('places', 'id NOT LIKE ''lt\_%''', GREATEST(:spots - :vendors, 0), jsonb_build_object(
  'id', '''lt_p_'' || g', 'vendor_id', 'NULL',
  'name', 't.name || '' '' || g',
  'data', 'jsonb_set(jsonb_set(t.data, ''{lat}'', to_jsonb((SELECT lat FROM lt_regions WHERE i = g % 12) + (random() - 0.5) * 0.3)), ''{lng}'', to_jsonb((SELECT lng FROM lt_regions WHERE i = g % 12) + (random() - 0.5) * 0.3))',
  'merged_into', 'NULL', 'hidden_at', 'NULL'));
-- Random vectors so pgvector queries do real work (Gemini is off). A
-- pool of 2,000 is shared out by id: making 768 random numbers for each of
-- 500,000 spots took the database over an hour on one core.
CREATE TEMP TABLE lt_vecs AS
SELECT i, (SELECT array_agg(random() - 0.5)::vector(768) FROM generate_series(1, 768) WHERE i IS NOT NULL) AS v
  FROM generate_series(0, 1999) i;
UPDATE places p SET embedding_vec = lt_vecs.v, embedding_model = 'loadtest'
  FROM lt_vecs WHERE lt_vecs.i = abs(hashtext(p.id)) % 2000 AND p.id LIKE 'lt\_%';

\echo offers
SELECT pg_temp.lt_clone('offers', 'id NOT LIKE ''lt\_%''', :vendors * 2, jsonb_build_object(
  'id', '''lt_o_'' || g', 'vendor_id', '''lt_v_'' || (1 + (g % {vendors}))', 'service_id', 'NULL'));

\echo reviews
-- (place, traveller) is unique: clone g is traveller g mod users; its place
-- index moves by one per round, so no traveller reviews a place twice.
SELECT pg_temp.lt_clone('reviews', 'id NOT LIKE ''lt\_%''', :reviews, jsonb_build_object(
  'id', '''lt_r_'' || g',
  'place_id', 'CASE WHEN ((g % {users}) * 31 + g / {users}) % {spots} < {vendors} THEN ''lt_v_'' || (1 + ((g % {users}) * 31 + g / {users}) % {spots}) ELSE ''lt_p_'' || (1 + ((g % {users}) * 31 + g / {users}) % {spots} - {vendors}) END',
  'vendor_id', 'CASE WHEN ((g % {users}) * 31 + g / {users}) % {spots} < {vendors} THEN ''lt_v_'' || (1 + ((g % {users}) * 31 + g / {users}) % {spots}) END',
  'traveller_id', '''lt_u_'' || (1 + g % {users})',
  'created_at', 'now() - (random() * interval ''180 days'')'));

\echo claims
SELECT pg_temp.lt_clone('claims', 'id NOT LIKE ''lt\_%''', :claims, jsonb_build_object(
  'id', '''lt_c_'' || g', 'code', '''LT'' || g', 'token', 'NULL',
  'offer_id', '''lt_o_'' || (1 + g % ({vendors} * 2))',
  'vendor_id', '''lt_v_'' || (1 + (1 + g % ({vendors} * 2)) % {vendors})',
  'place_id', '''lt_v_'' || (1 + (1 + g % ({vendors} * 2)) % {vendors})',
  'traveller_id', '''lt_u_'' || (1 + g % {users})',
  'claimed_at', 'now() - (random() * interval ''90 days'')'));

\echo place events
SELECT pg_temp.lt_clone('place_events', 'true', :events, jsonb_build_object(
  'id', '100000000 + g',
  'place_id', '''lt_v_'' || (1 + g % {vendors})', 'vendor_id', '''lt_v_'' || (1 + g % {vendors})',
  'user_id', '''lt_u_'' || (1 + (g * 31) % {users})',
  'actor_key', '''lt_u_'' || (1 + (g * 31) % {users})',
  'created_at', 'now() - (random() * interval ''90 days'')'));
SELECT setval(pg_get_serial_sequence('place_events', 'id'), (SELECT max(id) FROM place_events));


ANALYZE;
SELECT 'users' AS t, count(*) FROM users UNION ALL SELECT 'vendors', count(*) FROM vendors
UNION ALL SELECT 'spots', count(*) FROM places UNION ALL SELECT 'reviews', count(*) FROM reviews
UNION ALL SELECT 'claims', count(*) FROM claims UNION ALL SELECT 'place_events', count(*) FROM place_events;
