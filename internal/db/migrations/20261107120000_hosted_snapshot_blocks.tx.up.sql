-- The fingerprint of what the governance blocklist refused when a hosted
-- apt, RPM or apk snapshot was built: its indexes leave the refused packages
-- out, and a change to what is refused builds a new snapshot.
ALTER TABLE apt_snapshots ADD COLUMN built_blocks text NOT NULL DEFAULT '';
ALTER TABLE rpm_snapshots ADD COLUMN built_blocks text NOT NULL DEFAULT '';
ALTER TABLE apk_snapshots ADD COLUMN built_blocks text NOT NULL DEFAULT '';
