-- Only the schema can be restored. Never resume a writer that retains Google results.
BEGIN;
DROP FUNCTION purge_expired_map_data();
ALTER TABLE workflow_sessions DROP COLUMN retain_until;
ALTER TABLE participants ADD COLUMN matched_address text NOT NULL DEFAULT '';
ALTER TABLE drivers ADD COLUMN matched_address text NOT NULL DEFAULT '';
CREATE TABLE distance_cache (
    origin_lat double precision NOT NULL, origin_lng double precision NOT NULL,
    dest_lat double precision NOT NULL, dest_lng double precision NOT NULL,
    distance_meters double precision NOT NULL, duration_secs double precision NOT NULL,
    cached_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (origin_lat, origin_lng, dest_lat, dest_lng)
);
CREATE INDEX distance_cache_cached_at_idx ON distance_cache (cached_at);
COMMIT;
