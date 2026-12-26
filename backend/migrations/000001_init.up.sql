CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE users (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  email         TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL DEFAULT 'editor' CHECK (role IN ('editor','admin')),
  daily_token_limit INT NOT NULL DEFAULT 200000,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE refresh_tokens (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TIMESTAMPTZ NOT NULL,
  revoked_at TIMESTAMPTZ
);

CREATE TABLE sources (
  id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name           TEXT NOT NULL,
  feed_url       TEXT NOT NULL UNIQUE,
  language       TEXT NOT NULL DEFAULT 'en',
  poll_seconds   INT NOT NULL DEFAULT 120,
  etag           TEXT,
  last_modified  TEXT,
  failure_count  INT NOT NULL DEFAULT 0,
  next_fetch_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  is_active      BOOLEAN NOT NULL DEFAULT true
);

CREATE TABLE stories (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  title         TEXT NOT NULL,
  centroid      vector(768) NOT NULL,
  article_count INT NOT NULL DEFAULT 1,
  trend_score   REAL NOT NULL DEFAULT 0,
  last_alert_at TIMESTAMPTZ,
  first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_seen_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE articles (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  source_id     BIGINT NOT NULL REFERENCES sources(id),
  story_id      BIGINT REFERENCES stories(id) ON DELETE SET NULL,
  canonical_url TEXT NOT NULL UNIQUE,
  title         TEXT NOT NULL,
  content       TEXT NOT NULL,
  content_hash  TEXT NOT NULL UNIQUE,
  language      TEXT NOT NULL,
  status        TEXT NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending','ready','failed')),
  published_at  TIMESTAMPTZ NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE chunks (
  id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  article_id      BIGINT NOT NULL REFERENCES articles(id) ON DELETE CASCADE,
  position        INT NOT NULL,
  content         TEXT NOT NULL,
  embedding       vector(768) NOT NULL,
  embedding_model TEXT NOT NULL,
  tsv tsvector GENERATED ALWAYS AS (to_tsvector('simple', content)) STORED,
  UNIQUE (article_id, position)
);

CREATE TABLE conversations (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title      TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE messages (
  id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  role            TEXT NOT NULL CHECK (role IN ('user','assistant')),
  content         TEXT NOT NULL,
  citations       JSONB NOT NULL DEFAULT '[]',
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE drafts (
  id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  story_id       BIGINT NOT NULL REFERENCES stories(id) ON DELETE CASCADE,
  created_by     BIGINT NOT NULL REFERENCES users(id),
  language       TEXT NOT NULL,
  version        INT NOT NULL,
  body           JSONB NOT NULL,
  fact_check     JSONB,
  prompt_version TEXT NOT NULL,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (story_id, language, version)
);

CREATE TABLE alerts (
  id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  story_id   BIGINT NOT NULL REFERENCES stories(id) ON DELETE CASCADE,
  score      REAL NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE llm_usage (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id       BIGINT REFERENCES users(id) ON DELETE SET NULL,
  feature       TEXT NOT NULL,
  provider      TEXT NOT NULL,
  model         TEXT NOT NULL,
  input_tokens  INT NOT NULL,
  output_tokens INT NOT NULL,
  cost_usd      NUMERIC(12,6) NOT NULL,
  latency_ms    INT NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_sources_due      ON sources (next_fetch_at) WHERE is_active;
CREATE INDEX idx_articles_story   ON articles (story_id, published_at DESC);
CREATE INDEX idx_articles_pending ON articles (created_at) WHERE status = 'pending';
CREATE INDEX idx_stories_trend    ON stories (trend_score DESC, id DESC);
CREATE INDEX idx_stories_recent   ON stories (last_seen_at DESC);
CREATE INDEX idx_chunks_vector    ON chunks USING hnsw (embedding vector_cosine_ops);
CREATE INDEX idx_chunks_text      ON chunks USING gin (tsv);
CREATE INDEX idx_messages_conv    ON messages (conversation_id, id);
CREATE INDEX idx_alerts_recent    ON alerts (created_at DESC);
CREATE INDEX idx_usage_user_day   ON llm_usage (user_id, created_at);
