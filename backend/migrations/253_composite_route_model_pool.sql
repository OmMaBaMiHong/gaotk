ALTER TABLE composite_model_routes
    ADD COLUMN IF NOT EXISTS model_pool boolean NOT NULL DEFAULT false;
