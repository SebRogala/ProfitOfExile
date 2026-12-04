CREATE TABLE owners (
    id BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE devices
    ADD COLUMN owner_id BIGINT NULL REFERENCES owners(id) ON DELETE SET NULL;

CREATE INDEX idx_devices_owner_id ON devices(owner_id);
