-- Existing chats keep their independent reminder time and restart catch-up.
ALTER TABLE chats ADD COLUMN reminder_with_digest INTEGER NOT NULL DEFAULT 0 CHECK(reminder_with_digest IN (0,1));
ALTER TABLE chats ADD COLUMN active_since INTEGER NOT NULL DEFAULT 0;
-- Preserve legacy history, but never treat old generated prose as evidence.
ALTER TABLE research ADD COLUMN source_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE research ADD COLUMN forecast_place TEXT NOT NULL DEFAULT '';
PRAGMA user_version=3;
