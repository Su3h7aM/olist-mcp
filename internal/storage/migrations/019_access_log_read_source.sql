ALTER TABLE public.access_log
 ADD COLUMN read_source text NOT NULL DEFAULT '' CHECK (read_source IN ('', 'replica', 'read_through', 'live', 'mixed')),
 ADD COLUMN read_throughs integer NOT NULL DEFAULT 0 CHECK (read_throughs >= 0);
