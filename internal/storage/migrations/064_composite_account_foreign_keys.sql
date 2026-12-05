-- The existing foreign keys define the business relations. Keep their names
-- and validate the account keys before removing the old triggers.
SET LOCAL lock_timeout = '15s';

DO $$
DECLARE
    fk record;
    previous_target name;
    legacy_trigger record;
BEGIN
    FOR fk IN
        SELECT child.relname AS source_table, source.attname AS source_column,
               parent.relname AS target_table, target.attname AS target_column,
               c.conname, c.conkey, c.confkey, c.confmatchtype, c.confdeltype,
               c.confupdtype, c.condeferrable, c.convalidated, c.conenforced
          FROM pg_constraint c
          JOIN pg_class child ON child.oid = c.conrelid
          JOIN pg_class parent ON parent.oid = c.confrelid
          JOIN pg_attribute source ON source.attrelid = child.oid AND source.attnum = c.conkey[1]
          JOIN pg_attribute target ON target.attrelid = parent.oid AND target.attnum = c.confkey[1]
         WHERE c.contype = 'f' AND child.relnamespace = 'replica'::regnamespace
           AND parent.relnamespace = child.relnamespace
         ORDER BY parent.relname, child.relname, c.conname
    LOOP
        IF cardinality(fk.conkey) <> 1 OR cardinality(fk.confkey) <> 1 OR fk.target_column <> 'id'
           OR fk.confmatchtype <> 's' OR fk.confdeltype <> 'a' OR fk.confupdtype <> 'a'
           OR fk.condeferrable OR NOT fk.convalidated OR NOT fk.conenforced THEN
            RAISE EXCEPTION 'unexpected definition of replica.% constraint %', fk.source_table, fk.conname;
        END IF;

        IF previous_target IS DISTINCT FROM fk.target_table THEN
            EXECUTE format('ALTER TABLE replica.%I ADD CONSTRAINT %I UNIQUE (account_id, id)',
                           fk.target_table, fk.target_table || '_account_id_id_key');
            previous_target := fk.target_table;
        END IF;

        EXECUTE format(
            'ALTER TABLE replica.%I DROP CONSTRAINT %I, ADD CONSTRAINT %I '
            'FOREIGN KEY (account_id, %I) REFERENCES replica.%I (account_id, id) MATCH SIMPLE',
            fk.source_table, fk.conname, fk.conname, fk.source_column, fk.target_table);
    END LOOP;

    FOR legacy_trigger IN
        SELECT c.relname, t.tgname
          FROM pg_trigger t
          JOIN pg_class c ON c.oid = t.tgrelid
         WHERE t.tgfoid = 'replica.check_same_account()'::regprocedure
           AND c.relnamespace = 'replica'::regnamespace AND NOT t.tgisinternal
         ORDER BY c.relname, t.tgname
    LOOP
        EXECUTE format('DROP TRIGGER %I ON replica.%I', legacy_trigger.tgname, legacy_trigger.relname);
    END LOOP;
EXCEPTION WHEN lock_not_available THEN
    RAISE EXCEPTION 'replica foreign key migration could not acquire a lock within 15 seconds; retry when the system is quiet'
        USING ERRCODE = '55P03';
WHEN foreign_key_violation THEN
    RAISE EXCEPTION 'replica.% constraint % has a reference without a target in the same account',
                    fk.source_table, fk.conname
        USING ERRCODE = '23503', SCHEMA = 'replica', TABLE = fk.source_table, CONSTRAINT = fk.conname;
END $$;

DROP FUNCTION replica.protect_reference(regclass, name);
DROP FUNCTION replica.check_same_account();
