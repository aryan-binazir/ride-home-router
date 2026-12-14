CREATE TABLE route_calculations (
    calculated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_route_calculations_time ON route_calculations (calculated_at);
