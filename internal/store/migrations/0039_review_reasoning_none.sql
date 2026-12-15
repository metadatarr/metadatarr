-- Review and escalate reasoning default to none (#184): a paired test showed
-- low costs about 4x for no quality gain. The Balanced preset seeded from the
-- old defaults follows, unless it was edited since or the setting was chosen.
UPDATE ai_presets
SET steps = json_set(steps, '$.review.reasoning', 'none')
WHERE name = 'Balanced' AND created_at = updated_at
  AND json_extract(steps, '$.review.reasoning') = 'low'
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'ai_reasoning_subtitle_review');

UPDATE ai_presets
SET steps = json_set(steps, '$.escalate.reasoning', 'none')
WHERE name = 'Balanced' AND created_at = updated_at
  AND json_extract(steps, '$.escalate.reasoning') = 'low'
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'ai_reasoning_subtitle_escalate');
