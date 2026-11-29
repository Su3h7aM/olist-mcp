ALTER TABLE admin_audit ADD COLUMN fixed_filters_changed jsonb
    CHECK (jsonb_typeof(fixed_filters_changed) = 'array');
