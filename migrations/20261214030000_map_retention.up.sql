BEGIN;

DROP TABLE distance_cache;

-- An old route has no source timestamps, and old staged rows may include
-- provider labels. The foreign keys cascade to import rows and jobs.
DELETE FROM workflow_sessions WHERE kind IN ('route', 'import');
ALTER TABLE workflow_sessions ADD COLUMN retain_until timestamptz NOT NULL
    DEFAULT (clock_timestamp() + interval '24 hours');

-- The encrypted shadow can contain an older point or formatted address even
-- when the current plaintext is fresh. Roster addresses remain authoritative.
ALTER TABLE participants DROP COLUMN matched_address;
ALTER TABLE drivers DROP COLUMN matched_address;
UPDATE participants SET private_enc = NULL;
UPDATE drivers SET private_enc = NULL;

-- Use hours so changes to the database time zone or DST cannot extend the limit.
-- Keep this callable independently of the web process, including after restore.
CREATE FUNCTION purge_expired_map_data() RETURNS void LANGUAGE sql AS $$
    UPDATE participants SET lat=0, lng=0, geocoded_at=NULL, private_enc=NULL
    WHERE geocoded_at <= statement_timestamp() - interval '648 hours'
       OR geocoded_at > statement_timestamp()
       OR (geocoded_at IS NULL AND (lat<>0 OR lng<>0));
    UPDATE drivers SET lat=0, lng=0, geocoded_at=NULL, private_enc=NULL
    WHERE geocoded_at <= statement_timestamp() - interval '648 hours'
       OR geocoded_at > statement_timestamp()
       OR (geocoded_at IS NULL AND (lat<>0 OR lng<>0));
    UPDATE activity_locations SET lat=0, lng=0, geocoded_at=NULL
    WHERE geocoded_at <= statement_timestamp() - interval '648 hours'
       OR geocoded_at > statement_timestamp()
       OR (geocoded_at IS NULL AND (lat<>0 OR lng<>0));
    DELETE FROM workflow_sessions WHERE expires_at <= statement_timestamp();
$$;
SELECT purge_expired_map_data();

-- Historical handoffs include numbered ETA prefixes and generated navigation
-- URLs. Preserve rider lines, addresses and the user-entered departure/arrival.
UPDATE event_routes SET
    total_dropoff_distance_meters=0, distance_to_driver_home_meters=0, total_distance_meters=0,
    baseline_duration_secs=0, route_duration_secs=0, detour_secs=0, metrics_complete=false,
    driver_handoff=regexp_replace(regexp_replace(driver_handoff,
        '^Maps( leg [0-9]+ of [0-9]+)?: https://www[.]google[.]com/maps/dir/[^\n]*\n?', '', 'gn'),
        '^([0-9]+[.] )[0-9]{1,2}:[0-9]{2} (AM|PM) - ', '\1', 'gn'),
    parent_handoff=regexp_replace(parent_handoff,
        '^([0-9]+[.] )[0-9]{1,2}:[0-9]{2} (AM|PM) - ', '\1', 'gn');
UPDATE event_route_stops SET distance_from_prev_meters=0, cumulative_distance_meters=0,
    duration_from_prev_secs=0, cumulative_duration_secs=0;
UPDATE event_summaries SET total_distance_meters=0;

UPDATE route_feedback SET
    proposed=(SELECT coalesce(jsonb_agg(r - 'total_distance_meters' - 'route_duration_secs' - 'detour_secs' ORDER BY i), '[]')
              FROM jsonb_array_elements(proposed) WITH ORDINALITY AS routes(r,i)),
    final=(SELECT coalesce(jsonb_agg(r - 'total_distance_meters' - 'route_duration_secs' - 'detour_secs' ORDER BY i), '[]')
           FROM jsonb_array_elements(final) WITH ORDINALITY AS routes(r,i))
WHERE jsonb_typeof(proposed)='array' AND jsonb_typeof(final)='array';

COMMIT;
