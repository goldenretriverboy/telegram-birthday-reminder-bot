ALTER TABLE chats ADD COLUMN reminder_text TEXT NOT NULL DEFAULT '';
ALTER TABLE chats ADD COLUMN reminder_repeat TEXT NOT NULL DEFAULT '';
ALTER TABLE chats ADD COLUMN reminder_minute INTEGER NOT NULL DEFAULT 0 CHECK (reminder_minute BETWEEN 0 AND 1439);
ALTER TABLE chats ADD COLUMN reminder_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chats ADD COLUMN reminder_birthdays INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chats ADD COLUMN reminder_since INTEGER NOT NULL DEFAULT 0;

-- Only an explicitly customized v1 message represents a configured reminder.
UPDATE chats SET reminder_text=collection, reminder_repeat='10', reminder_minute=minute,
                 reminder_enabled=1, reminder_birthdays=1
WHERE collection <> 'Сегодня 10-е — скидываемся на именинников месяца' AND trim(collection) <> '';
ALTER TABLE chats DROP COLUMN collection;

-- Preserve delivery history and avoid resending a message on upgrade day.
UPDATE outbox SET kind='reminder' WHERE kind='collection';
UPDATE dialogs SET action='reminder_text' WHERE action='collection';
PRAGMA user_version=2;
