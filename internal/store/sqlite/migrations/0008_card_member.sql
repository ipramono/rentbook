-- Alias of the card member (config card_members), never the name (SPEC.md §3).
ALTER TABLE transactions ADD COLUMN card_member TEXT NOT NULL DEFAULT '';
