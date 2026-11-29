DO $$
DECLARE relation record;
BEGIN
 FOR relation IN
  SELECT child.relname AS table_name, source.attname AS column_name
  FROM pg_constraint fk
  JOIN pg_class child ON child.oid = fk.conrelid
  JOIN pg_class parent ON parent.oid = fk.confrelid
  JOIN pg_attribute source ON source.attrelid = child.oid AND fk.conkey = ARRAY[source.attnum]
  WHERE fk.contype = 'f' AND child.relnamespace = 'replica'::regnamespace
   AND parent.relnamespace = child.relnamespace
  ORDER BY child.relname, source.attname
 LOOP
  EXECUTE format('CREATE INDEX ON replica.%I (account_id, %I)', relation.table_name, relation.column_name);
 END LOOP;
END $$;

-- Virtual columns expose existing observations without a heap rewrite or backfill.
ALTER TABLE replica.contato
 ADD COLUMN email text GENERATED ALWAYS AS (raw->>'email') VIRTUAL,
 ADD COLUMN phone text GENERATED ALWAYS AS (raw->>'telefone') VIRTUAL;
GRANT SELECT (email, phone) ON replica.contato TO gateway_replica_reader;

ALTER TABLE replica.produto
 DROP COLUMN preco,
 ADD COLUMN preco numeric GENERATED ALWAYS AS (
  CASE WHEN jsonb_typeof((CASE WHEN detail_loaded THEN raw ELSE list_item END)#>'{precos,preco}') = 'number'
   THEN ((CASE WHEN detail_loaded THEN raw ELSE list_item END)#>'{precos,preco}')::numeric END
 ) VIRTUAL,
 ADD COLUMN brand text GENERATED ALWAYS AS (CASE WHEN detail_loaded THEN raw#>>'{marca,nome}' END) VIRTUAL;
GRANT SELECT (preco, brand) ON replica.produto TO gateway_replica_reader;
