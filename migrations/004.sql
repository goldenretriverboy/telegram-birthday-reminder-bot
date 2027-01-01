-- Free text written by the model for one date, validated again on every read.
ALTER TABLE research ADD COLUMN mood TEXT NOT NULL DEFAULT '';
PRAGMA user_version=4;
