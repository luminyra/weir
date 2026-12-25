-- The users and machines that ward deleted, of the apps that weir lets in,
-- with a member or without. Their access tokens live a little longer, and
-- must make no member and no key. ward does not reuse IDs.
CREATE TABLE ward_deletions (
	ward_app_id TEXT NOT NULL,
	ward_user_id TEXT NOT NULL,
	deleted_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (ward_app_id, ward_user_id)
);

-- Those that weir heard of before.
INSERT INTO ward_deletions (ward_app_id, ward_user_id, deleted_at)
SELECT m.ward_app_id, m.ward_user_id, min(a.created_at)
FROM audit_log a JOIN members m ON m.id::text = a.resource_id
WHERE a.resource = 'member' AND a.action = 'disable' AND a.detail->>'reason' = 'ward user deleted' AND m.ward_user_id <> ''
GROUP BY m.ward_app_id, m.ward_user_id;
