ALTER TABLE replica.service_orders ADD CONSTRAINT service_orders_account_id_id_key UNIQUE (account_id, id);

ALTER TABLE replica.invoices
 ADD COLUMN origin_type_raw text,
 ADD COLUMN origin_order_id bigint,
 ADD COLUMN origin_purchase_order_id bigint,
 ADD COLUMN origin_invoice_id bigint,
 ADD COLUMN origin_service_order_id bigint,
 ADD CONSTRAINT invoices_origin_order_fkey FOREIGN KEY (account_id, origin_order_id) REFERENCES replica.orders(account_id, id),
 ADD CONSTRAINT invoices_origin_purchase_order_fkey FOREIGN KEY (account_id, origin_purchase_order_id) REFERENCES replica.purchase_orders(account_id, id),
 ADD CONSTRAINT invoices_origin_invoice_fkey FOREIGN KEY (account_id, origin_invoice_id) REFERENCES replica.invoices(account_id, id),
 ADD CONSTRAINT invoices_origin_service_order_fkey FOREIGN KEY (account_id, origin_service_order_id) REFERENCES replica.service_orders(account_id, id),
 ADD CONSTRAINT invoices_origin_count_check CHECK (num_nonnulls(origin_order_id, origin_purchase_order_id, origin_invoice_id, origin_service_order_id) <= 1),
 ADD CONSTRAINT invoices_origin_invoice_same_check CHECK (origin_invoice_id IS NULL OR origin_invoice_id <> id);

UPDATE replica.invoices SET origin_type_raw = COALESCE(detail #>> '{origem,tipo}', list_item #>> '{origem,tipo}', raw #>> '{origem,tipo}');

CREATE INDEX invoices_origin_order_idx ON replica.invoices (account_id, origin_order_id);
CREATE INDEX invoices_origin_purchase_order_idx ON replica.invoices (account_id, origin_purchase_order_id);
CREATE INDEX invoices_origin_invoice_idx ON replica.invoices (account_id, origin_invoice_id);
CREATE INDEX invoices_origin_service_order_idx ON replica.invoices (account_id, origin_service_order_id);

GRANT SELECT (origin_type_raw, origin_order_id, origin_purchase_order_id, origin_invoice_id, origin_service_order_id)
 ON replica.invoices TO gateway_replica_reader;

SELECT replica.refresh_change_triggers();
