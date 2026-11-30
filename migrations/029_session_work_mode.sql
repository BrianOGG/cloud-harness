ALTER TABLE session_preferences ADD COLUMN work_mode TEXT NOT NULL DEFAULT 'normal' CHECK (work_mode IN ('normal', 'plan'));
