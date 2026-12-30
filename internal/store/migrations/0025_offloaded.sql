-- Schema 25: a model offloaded (docs/spec.md, § 6 "Working with models"): its
-- file sent to the Recycle Bin by the person, to be downloaded again from its
-- source, its row kept missing with all the person said of it. When, in ms;
-- NULL for a model that wasn't. Its file back by any way (downloaded again,
-- put back from the Recycle Bin, relinked) is the model present again, and
-- no longer offloaded.

ALTER TABLE models ADD COLUMN offloaded_ms INTEGER;

CREATE TRIGGER models_back AFTER UPDATE OF state ON models
WHEN new.state = 'present' AND new.offloaded_ms IS NOT NULL BEGIN
    UPDATE models SET offloaded_ms = NULL WHERE id = new.id;
END;
