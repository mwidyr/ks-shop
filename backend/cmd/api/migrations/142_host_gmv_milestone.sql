-- Host GMV Milestone Celebrations (Telegram): a separate notification next to the PCS-based Host Milestone. Its settings
-- live in the same telegram_config JSON ("host_gmv_milestone", defaults apply until saved). Per the client's spec the PCS
-- feature is switched off for current operations (it keeps all its settings and can be switched back on in Telegram
-- Settings), while the GMV feature is on by default.
UPDATE store_settings
SET value = jsonb_set(value::jsonb, '{host_milestone,enabled}', 'false'::jsonb)::text
WHERE key = 'telegram_config' AND value LIKE '{%' AND value::jsonb ? 'host_milestone';
