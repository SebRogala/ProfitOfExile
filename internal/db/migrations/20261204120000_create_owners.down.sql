DROP INDEX IF EXISTS idx_devices_owner_id;
ALTER TABLE devices DROP COLUMN IF EXISTS owner_id;
DROP TABLE IF EXISTS owners;
