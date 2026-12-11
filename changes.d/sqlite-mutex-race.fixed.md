- The agent's session store uses `modernc.org/sqlite` 1.29.0, where
  1.21.1 had a data race: opening connections at the same time while
  SQLite's pool of mutexes grew could read that pool unlocked.
