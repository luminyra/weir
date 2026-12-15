-- Members of ward's users, created on their first call, and the ward
-- organization a project stands for.
ALTER TABLE members ADD COLUMN ward_app_id text NOT NULL DEFAULT '',
    ADD COLUMN ward_user_id text NOT NULL DEFAULT '',
    ADD CHECK ((ward_app_id = '') = (ward_user_id = ''));
CREATE UNIQUE INDEX members_ward ON members (ward_app_id, ward_user_id) WHERE ward_user_id <> '';

ALTER TABLE projects ADD COLUMN ward_organization_id text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX projects_ward ON projects (ward_organization_id) WHERE ward_organization_id <> '';
