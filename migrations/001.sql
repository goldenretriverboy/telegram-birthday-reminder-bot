CREATE TABLE chats (
 id INTEGER PRIMARY KEY AUTOINCREMENT, chat_id INTEGER UNIQUE NOT NULL, title TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','active','disabled','removed')),
 removed_at INTEGER NOT NULL DEFAULT 0,
 city TEXT NOT NULL DEFAULT 'Алматы', lat REAL NOT NULL DEFAULT 43.2389, lon REAL NOT NULL DEFAULT 76.8897,
 zone TEXT NOT NULL DEFAULT 'Asia/Almaty', minute INTEGER NOT NULL DEFAULT 540 CHECK(minute BETWEEN 0 AND 1439),
 reminders INTEGER NOT NULL DEFAULT 1, pin INTEGER NOT NULL DEFAULT 1,
 collection TEXT NOT NULL DEFAULT 'Сегодня 10-е — скидываемся на именинников месяца'
);
CREATE TABLE birthdays (
 chat INTEGER REFERENCES chats(id) ON DELETE CASCADE, normalized TEXT, name TEXT, username TEXT,
 user_id INTEGER, day INTEGER, month INTEGER, year INTEGER, PRIMARY KEY(chat,normalized)
);
CREATE TABLE dialogs (
 chat INTEGER REFERENCES chats(id) ON DELETE CASCADE, actor INTEGER, token TEXT, action TEXT, expires INTEGER,
 PRIMARY KEY(actor,token)
);
CREATE TABLE credentials (
 chat INTEGER PRIMARY KEY REFERENCES chats(id) ON DELETE CASCADE, ciphertext BLOB NOT NULL, suffix TEXT,
 model TEXT, actor INTEGER, enabled INTEGER DEFAULT 1
);
CREATE TABLE research (
 chat INTEGER REFERENCES chats(id) ON DELETE CASCADE, date TEXT, category TEXT DEFAULT '',
 items TEXT DEFAULT '[]', forecast TEXT DEFAULT '', phrase TEXT DEFAULT '', attempts INTEGER DEFAULT 0,
 refreshes INTEGER DEFAULT 0, PRIMARY KEY(chat,date)
);
CREATE TABLE outbox (
 chat INTEGER REFERENCES chats(id) ON DELETE CASCADE, date TEXT, kind TEXT, status TEXT DEFAULT 'pending',
 message_id INTEGER, unpin TEXT, PRIMARY KEY(chat,date,kind)
);
PRAGMA user_version=1;
