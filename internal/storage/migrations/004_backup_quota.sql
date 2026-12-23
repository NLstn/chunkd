ALTER TABLE Servers ADD COLUMN backup_quota_bytes INTEGER NOT NULL DEFAULT 0 CHECK (backup_quota_bytes >= 0);
