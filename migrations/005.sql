-- The last search outcome of a date, shown to administrators only.
ALTER TABLE research ADD COLUMN outcome TEXT NOT NULL DEFAULT '';
-- Public holidays are on by default. Each group may correct single dates.
ALTER TABLE chats ADD COLUMN holidays INTEGER NOT NULL DEFAULT 1 CHECK(holidays IN (0,1));
CREATE TABLE daysoff (
 chat INTEGER REFERENCES chats(id) ON DELETE CASCADE, date TEXT, off INTEGER NOT NULL CHECK(off IN (0,1)),
 PRIMARY KEY(chat,date)
);
PRAGMA user_version=5;
