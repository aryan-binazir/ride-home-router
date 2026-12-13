CREATE INDEX idx_participants_active_name ON participants (name) WHERE deleted_at IS NULL;
CREATE INDEX idx_drivers_active_name ON drivers (name) WHERE deleted_at IS NULL;
