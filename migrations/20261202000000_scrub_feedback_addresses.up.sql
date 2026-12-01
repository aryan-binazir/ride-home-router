-- Route feedback written before schema version 2 copied home addresses (and always-zero coordinates) into input.
-- Remove them from rows the current writer did not produce; IDs, capacities, van assignments and order stay.
UPDATE route_feedback
SET schema_version = 2,
    input = input || jsonb_build_object(
        'activity', CASE WHEN jsonb_typeof(input -> 'activity') = 'object'
            THEN (input -> 'activity') - 'lat' - 'lng' ELSE input -> 'activity' END,
        'drivers', CASE WHEN jsonb_typeof(input -> 'drivers') = 'array'
            THEN COALESCE((SELECT jsonb_agg(CASE WHEN jsonb_typeof(driver) = 'object' THEN driver - 'address' - 'lat' - 'lng' ELSE driver END ORDER BY position)
                           FROM jsonb_array_elements(input -> 'drivers') WITH ORDINALITY AS listed(driver, position)), '[]'::jsonb)
            ELSE input -> 'drivers' END,
        'participants', CASE WHEN jsonb_typeof(input -> 'participants') = 'array'
            THEN COALESCE((SELECT jsonb_agg(CASE WHEN jsonb_typeof(participant) = 'object' THEN participant - 'address' - 'lat' - 'lng' ELSE participant END ORDER BY position)
                           FROM jsonb_array_elements(input -> 'participants') WITH ORDINALITY AS listed(participant, position)), '[]'::jsonb)
            ELSE input -> 'participants' END)
WHERE schema_version < 2;
