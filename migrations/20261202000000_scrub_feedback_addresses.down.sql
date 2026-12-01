-- The removed address copies are gone by design and are not restored. The scrub changed no schema, so stepping
-- the version back leaves nothing else to undo. Do not pair a rollback with an image older than v0.9.3: earlier
-- images write addresses into route feedback again.
SELECT 1;
