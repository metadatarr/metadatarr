-- Factor an AI logo was enlarged by to reach the minimum size, when the model
-- drew it smaller than asked (0 = as drawn).
ALTER TABLE ai_logos ADD COLUMN enlarged REAL NOT NULL DEFAULT 0;
