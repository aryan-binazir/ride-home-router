-- Route feedback written before schema version 2 copied home addresses and coordinates into input.
-- Remove them from rows the current writer did not produce; IDs, capacities, van assignments, order and any
-- other keys stay.
UPDATE route_feedback
SET schema_version = 2,
    input = input
        || CASE WHEN jsonb_typeof(input -> 'activity') = 'object'
            THEN jsonb_build_object('activity', (input -> 'activity') - 'lat' - 'lng') ELSE '{}'::jsonb END
        || CASE WHEN jsonb_typeof(input -> 'drivers') = 'array'
            THEN jsonb_build_object('drivers', COALESCE((
                SELECT jsonb_agg(CASE WHEN jsonb_typeof(driver) = 'object' THEN driver - 'address' - 'lat' - 'lng' ELSE driver END ORDER BY position)
                FROM jsonb_array_elements(input -> 'drivers') WITH ORDINALITY AS listed(driver, position)), '[]'::jsonb))
            ELSE '{}'::jsonb END
        || CASE WHEN jsonb_typeof(input -> 'participants') = 'array'
            THEN jsonb_build_object('participants', COALESCE((
                SELECT jsonb_agg(CASE WHEN jsonb_typeof(participant) = 'object' THEN participant - 'address' - 'lat' - 'lng' ELSE participant END ORDER BY position)
                FROM jsonb_array_elements(input -> 'participants') WITH ORDINALITY AS listed(participant, position)), '[]'::jsonb))
            ELSE '{}'::jsonb END
WHERE schema_version < 2 AND jsonb_typeof(input) = 'object';
