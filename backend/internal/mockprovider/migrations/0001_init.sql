-- Mock provider schema (D-07, D-11). It shares no table with the app.

-- One row per idempotency key. The primary key stops a second message for the same key.
CREATE TABLE messages (
  idempotency_key text        PRIMARY KEY,
  channel         text        NOT NULL CHECK (channel IN ('sms', 'email')),
  recipient       text        NOT NULL,
  subject         text        NOT NULL DEFAULT '',
  text            text        NOT NULL,
  html            text        NOT NULL DEFAULT '',
  message_id      text        NOT NULL UNIQUE,
  created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX messages_created_idx ON messages (created_at);

-- One row per valid request. arrived_at is the arrival time before any injected delay (D-08).
CREATE TABLE requests (
  id              bigserial   PRIMARY KEY,
  channel         text        NOT NULL CHECK (channel IN ('sms', 'email')),
  idempotency_key text        NOT NULL,
  arrived_at      timestamptz NOT NULL,
  result          text        NOT NULL DEFAULT 'pending'
                  CHECK (result IN ('pending', 'accepted', 'replayed', 'rate_limited',
                                    'server_error', 'lost', 'abandoned'))
);
CREATE INDEX requests_key_idx ON requests (idempotency_key);
CREATE INDEX requests_arrived_idx ON requests (arrived_at);
