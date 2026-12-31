DROP INDEX `idx_intent_tokens_session_id`;

DELETE FROM `intent_tokens` WHERE `id` NOT IN (
  SELECT MAX(`id`) FROM `intent_tokens` GROUP BY `discord_user_id`
);

DROP INDEX `idx_intent_tokens_discord_user_id`;
CREATE UNIQUE INDEX `idx_intent_tokens_discord_user_id` ON `intent_tokens`(`discord_user_id`);

ALTER TABLE `intent_tokens` DROP COLUMN `session_id`;
