-- Speakers can be driven together as one playback target.
-- Members are stored as a JSON array of device IDs; each device is in at most one group.
CREATE TABLE device_groups (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  members TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
