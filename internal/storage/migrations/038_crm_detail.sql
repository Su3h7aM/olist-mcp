CREATE TABLE replica.crm_actions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 crm_subject_id bigint REFERENCES replica.crm_subjects(id),
 contact_id bigint REFERENCES replica.contacts(id),
 user_id bigint REFERENCES replica.users(id),
 responsible_user_id bigint REFERENCES replica.users(id),
 description text,
 action_completed boolean,
 date_type text CHECK (date_type <> ''),
 date timestamptz,
 created_at timestamptz,
 completed_at timestamptz,
 detail jsonb,
 detail_pending boolean NOT NULL DEFAULT false,
 detail_checked_at timestamptz,
 list_item jsonb,
 list_revision bigint,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

CREATE TABLE replica.crm_annotations (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL CHECK (olist_id > 0),
 crm_subject_id bigint REFERENCES replica.crm_subjects(id),
 annotation text,
 date timestamptz,
 list_item jsonb,
 list_revision bigint,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 missed_scans smallint NOT NULL DEFAULT 0,
 UNIQUE (account_id, olist_id)
);

DO $$
DECLARE resource text;
BEGIN
 FOREACH resource IN ARRAY ARRAY['crm_actions', 'crm_annotations'] LOOP
  EXECUTE format('CREATE TABLE replica.%I (
   account_id uuid PRIMARY KEY REFERENCES accounts(id),
   revision bigint NOT NULL,
   ready boolean NOT NULL DEFAULT false
  )', resource || '_scan');
  PERFORM replica.protect_table(format('replica.%I', resource || '_scan')::regclass);
 END LOOP;
END $$;

CREATE INDEX ON replica.crm_actions (account_id, crm_subject_id);
CREATE INDEX ON replica.crm_actions (account_id, contact_id);
CREATE INDEX ON replica.crm_actions (account_id, user_id);
CREATE INDEX ON replica.crm_actions (account_id, responsible_user_id);
CREATE INDEX ON replica.crm_actions (account_id, olist_id) WHERE detail_pending AND deleted_at IS NULL;
CREATE INDEX ON replica.crm_annotations (account_id, crm_subject_id);

SELECT replica.protect_table('replica.crm_actions');
SELECT replica.protect_table('replica.crm_annotations');

SELECT replica.protect_reference('replica.crm_actions', 'crm_subject_id');
SELECT replica.protect_reference('replica.crm_actions', 'contact_id');
SELECT replica.protect_reference('replica.crm_actions', 'user_id');
SELECT replica.protect_reference('replica.crm_actions', 'responsible_user_id');
SELECT replica.protect_reference('replica.crm_annotations', 'crm_subject_id');

-- A subject that misses two complete list sweeps also loses its children.
CREATE TRIGGER mark_actions_deleted AFTER UPDATE OF deleted_at ON replica.crm_subjects
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('crm_actions', 'crm_subject_id');

CREATE TRIGGER mark_annotations_deleted AFTER UPDATE OF deleted_at ON replica.crm_subjects
FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION replica.mark_children_deleted('crm_annotations', 'crm_subject_id');

-- The markers arrive from a route of their own and have their own revision.
ALTER TABLE replica.crm_subjects
 ADD COLUMN markers jsonb,
 ADD COLUMN markers_revision bigint;
GRANT SELECT (markers, markers_revision) ON replica.crm_subjects TO gateway_replica_reader;
