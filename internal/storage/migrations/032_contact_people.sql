-- Group d of the replica parity work: the people of a contact and the
-- documented contact fields that the replica did not type yet.

-- The documented contact fields that the parity work types. An enumeration the
-- contract types as an integer keeps a bigint column, as orders.status does, and
-- a string enumeration keeps text. A column keeps the upstream code: the
-- reviewed slug set lives in the query descriptor, which maps it once.
DO $$
DECLARE field record;
BEGIN
 FOR field IN SELECT * FROM (VALUES
  ('trade_name','text'), ('state_registration','text'), ('city_registration','text'),
  ('rg','text'), ('mobile_phone','text'), ('additional_phone','text'),
  ('invoice_email','text'), ('site','text'), ('crm_status','text'),
  ('tax_regime','bigint'), ('marital_status','bigint'), ('sex','text'),
  ('birth_date','date'), ('profession','text'), ('nationality','text'),
  ('father_name','text'), ('mother_name','text'), ('father_cpf','text'), ('mother_cpf','text'),
  ('credit_limit','numeric'), ('notes','text'), ('contact_notes','text'),
  ('created_at','timestamptz'), ('address','jsonb'), ('billing_address','jsonb')
 ) AS fields(column_name, data_type)
 LOOP
  EXECUTE format('ALTER TABLE replica.contacts ADD COLUMN %I %s', field.column_name, field.data_type);
  EXECUTE format('GRANT SELECT (%I) ON replica.contacts TO gateway_replica_reader', field.column_name);
 END LOOP;
END $$;

-- The contact detail embeds its seller and its price list; both are references.
ALTER TABLE replica.contacts
 ADD COLUMN seller_id bigint REFERENCES replica.sellers(id),
 ADD COLUMN price_list_id bigint REFERENCES replica.price_lists(id);
SELECT replica.protect_reference('replica.contacts', 'seller_id');
SELECT replica.protect_reference('replica.contacts', 'price_list_id');
CREATE INDEX ON replica.contacts (account_id, seller_id);
CREATE INDEX ON replica.contacts (account_id, price_list_id);

-- A person of a contact has an identity only through its contact: the contract
-- documents its ID as nullable, so the parent ID and the position are the key.
CREATE TABLE replica.contact_people (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 contact_id bigint NOT NULL REFERENCES replica.contacts(id),
 olist_id bigint CHECK (olist_id > 0),
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 name text,
 phone text,
 extension text,
 email text,
 sector text,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 revision bigint NOT NULL,
 UNIQUE (contact_id, ordinal)
);
SELECT replica.protect_table('replica.contact_people');
SELECT replica.protect_reference('replica.contact_people', 'contact_id');
CREATE INDEX ON replica.contact_people (account_id, contact_id);
