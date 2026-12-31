ALTER TABLE `intent_tokens` ADD COLUMN `session_id` integer;

UPDATE `intent_tokens` SET `session_id` = (
  SELECT MAX(s.`id`) FROM `user_sessions` s WHERE s.`discord_user_id` = `intent_tokens`.`discord_user_id`
);

-- A token whose user had no session cannot be linked; it already failed the guild check, so drop it.
DELETE FROM `intent_tokens` WHERE `session_id` IS NULL;

DROP INDEX `idx_intent_tokens_discord_user_id`;
CREATE INDEX `idx_intent_tokens_discord_user_id` ON `intent_tokens`(`discord_user_id`);
CREATE UNIQUE INDEX `idx_intent_tokens_session_id` ON `intent_tokens`(`session_id`);
