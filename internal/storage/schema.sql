CREATE TABLE IF NOT EXISTS metadata (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS files (
    path         TEXT PRIMARY KEY,
    size         INTEGER NOT NULL,
    mtime_ns     INTEGER NOT NULL,
    content_hash TEXT NOT NULL,
    language     TEXT NOT NULL,
    pkg_path     TEXT NOT NULL,
    indexed_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS files_pkg ON files(pkg_path);

CREATE TABLE IF NOT EXISTS packages (
    pkg_path   TEXT PRIMARY KEY,
    language   TEXT NOT NULL,
    export_hash TEXT NOT NULL,
    deps       TEXT NOT NULL,
    ill_typed  INTEGER NOT NULL,
    indexed_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS symbols (
    id         INTEGER PRIMARY KEY,
    symbol_id  TEXT NOT NULL UNIQUE,
    name       TEXT NOT NULL,
    qualified  TEXT NOT NULL,
    normalized TEXT NOT NULL,
    kind       TEXT NOT NULL,
    language   TEXT NOT NULL,
    file       TEXT NOT NULL,
    line       INTEGER NOT NULL,
    col        INTEGER NOT NULL,
    end_line   INTEGER NOT NULL,
    signature  TEXT,
    parent_id  TEXT,
    exported   INTEGER NOT NULL,
    pkg_path   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS symbols_name ON symbols(name);
CREATE INDEX IF NOT EXISTS symbols_pkg ON symbols(pkg_path);

CREATE VIRTUAL TABLE IF NOT EXISTS symbols_fts USING fts5(
    name, qualified,
    content='symbols', content_rowid='id', tokenize='trigram'
);
CREATE VIRTUAL TABLE IF NOT EXISTS symbols_fts_aux USING fts5(
    normalized,
    content='symbols', content_rowid='id', tokenize='unicode61'
);

CREATE TRIGGER IF NOT EXISTS symbols_ai AFTER INSERT ON symbols BEGIN
  INSERT INTO symbols_fts(rowid,name,qualified) VALUES (new.id,new.name,new.qualified);
  INSERT INTO symbols_fts_aux(rowid,normalized) VALUES (new.id,new.normalized);
END;
CREATE TRIGGER IF NOT EXISTS symbols_ad AFTER DELETE ON symbols BEGIN
  INSERT INTO symbols_fts(symbols_fts,rowid,name,qualified)
    VALUES('delete', old.id, old.name, old.qualified);
  INSERT INTO symbols_fts_aux(symbols_fts_aux,rowid,normalized)
    VALUES('delete', old.id, old.normalized);
END;
CREATE TRIGGER IF NOT EXISTS symbols_au AFTER UPDATE ON symbols BEGIN
  INSERT INTO symbols_fts(symbols_fts,rowid,name,qualified)
    VALUES('delete', old.id, old.name, old.qualified);
  INSERT INTO symbols_fts(rowid,name,qualified) VALUES (new.id,new.name,new.qualified);
  INSERT INTO symbols_fts_aux(symbols_fts_aux,rowid,normalized)
    VALUES('delete', old.id, old.normalized);
  INSERT INTO symbols_fts_aux(rowid,normalized) VALUES (new.id,new.normalized);
END;

CREATE TABLE IF NOT EXISTS refs (
    id            INTEGER PRIMARY KEY,
    from_symbol_id TEXT,
    to_symbol_id  TEXT NOT NULL,
    file          TEXT NOT NULL,
    line          INTEGER NOT NULL,
    col           INTEGER NOT NULL,
    kind          TEXT NOT NULL,
    role          TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS refs_to ON refs(to_symbol_id);
CREATE INDEX IF NOT EXISTS refs_from ON refs(from_symbol_id);

CREATE TABLE IF NOT EXISTS method_sets (
    type_symbol_id TEXT PRIMARY KEY,
    is_interface   INTEGER NOT NULL,
    method_count   INTEGER NOT NULL,
    tricky         INTEGER NOT NULL,
    methods        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ms_count ON method_sets(method_count);

CREATE TABLE IF NOT EXISTS index_state (
    source     TEXT PRIMARY KEY,
    revision   TEXT NOT NULL,
    indexed_at INTEGER NOT NULL
);
