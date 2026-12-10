-- Device IDs of the relays asked to send a wake-up packet, so only those
-- devices can report on the wake (host names are not unique).
ALTER TABLE power_actions ADD COLUMN relay_ids text[] NOT NULL DEFAULT '{}';
