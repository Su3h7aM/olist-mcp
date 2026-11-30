-- Keep the path observed in product payloads separate from the current tree.
ALTER TABLE replica.product_categories ADD COLUMN category_path text;
GRANT SELECT (category_path) ON replica.product_categories TO gateway_replica_reader;
