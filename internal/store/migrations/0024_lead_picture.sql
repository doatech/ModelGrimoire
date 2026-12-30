-- Schema 24: the picture the person chose to show a model by, shown first
-- of its pictures (docs/spec.md, § 6 "Working with models"): named by where
-- it comes from, never by its place among the model's pictures, which moves
-- as samples, pictures beside it and the person's own come and go. "" for
-- none: the first in their own order, as before.

ALTER TABLE models ADD COLUMN lead TEXT NOT NULL DEFAULT '';
