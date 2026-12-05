ALTER TABLE users ADD COLUMN locale text CHECK (locale IN ('zh-CN', 'en'));
