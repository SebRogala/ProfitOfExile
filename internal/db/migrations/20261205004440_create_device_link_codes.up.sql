CREATE TABLE device_link_codes (
    code TEXT PRIMARY KEY,
    device_fingerprint TEXT NOT NULL UNIQUE REFERENCES devices(fingerprint) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL
);
