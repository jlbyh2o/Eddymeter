-- +goose Up
-- Saved Explore views. A view belongs to the user who saved it and is
-- personal (only its owner sees it) or shared (every user sees it). state
-- is the Explore page's URL state as a JSON object with a version field,
-- so later changes to that state can migrate old views; the application
-- validates it before storing it.
--
-- Names are unique per owner, ignoring letter case: name_key is the name as
-- the application folds it for comparison, so the rule doesn't depend on
-- the database's collation.
--
-- When a user is deleted, their personal views are deleted with them (see
-- the trigger below) and their shared views stay shared with no owner
-- (owner_id NULL), so links to them keep working. Admins can still rename,
-- update, or delete those views.
CREATE TABLE saved_views (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL CHECK (name <> ''),
    name_key   text NOT NULL,
    owner_id   bigint REFERENCES users (id) ON DELETE SET NULL,
    shared     boolean NOT NULL DEFAULT false,
    state      jsonb NOT NULL CHECK (jsonb_typeof(state) = 'object' AND state ? 'version'),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT saved_views_owned_or_shared CHECK (owner_id IS NOT NULL OR shared),
    CONSTRAINT saved_views_name_key UNIQUE (owner_id, name_key)
);

CREATE INDEX saved_views_shared_idx ON saved_views (id) WHERE shared;

-- Deletes a user's personal views before the user. The foreign key then
-- clears owner_id on the shared views that are left.
-- +goose StatementBegin
CREATE FUNCTION saved_views_delete_personal() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM saved_views WHERE owner_id = OLD.id AND NOT shared;
    RETURN OLD;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER users_delete_personal_views
    BEFORE DELETE ON users
    FOR EACH ROW EXECUTE FUNCTION saved_views_delete_personal();

-- +goose Down
DROP TRIGGER users_delete_personal_views ON users;
DROP FUNCTION saved_views_delete_personal();
DROP TABLE saved_views;
