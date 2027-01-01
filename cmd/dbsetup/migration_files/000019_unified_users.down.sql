DO $$ BEGIN
    IF EXISTS (SELECT FROM web_accounts) OR
       EXISTS (SELECT FROM subscription_queue WHERE telegram_document_url IS NULL) THEN
        RAISE EXCEPTION 'Web accounts or uploads exist. Restore from backup or reconcile first.';
    END IF;
END $$;
DROP TABLE telegram_links, web_sessions;
ALTER TABLE subscription_queue DROP COLUMN failures, DROP CONSTRAINT subscription_queue_subscriber_id_key,
    ALTER COLUMN telegram_document_url SET NOT NULL;
ALTER TABLE subscribers DROP CONSTRAINT subscribers_chat_id_key;
UPDATE subscribers SET chat_id = legacy_chat_id WHERE legacy_chat_id IS NOT NULL;
ALTER TABLE subscribers DROP COLUMN legacy_chat_id, DROP COLUMN telegram_user_id,
    DROP COLUMN web_id, DROP COLUMN is_telegram_enabled, ALTER COLUMN chat_id SET NOT NULL;
DROP TABLE web_accounts;
