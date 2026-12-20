CREATE TABLE IF NOT EXISTS subscribers (
    id UUID PRIMARY KEY,
    chat_id BIGINT NOT NULL,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    preferences VARCHAR(20)[] NOT NULL DEFAULT ARRAY[]::VARCHAR[],
    CONSTRAINT valid_preferences CHECK (preferences <@ ARRAY[
        'Software',
        'Product',
        'AI/ML/Data',
        'Quant',
        'Hardware'
    ]::VARCHAR[])
);
