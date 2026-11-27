-- +goose Up
CREATE TABLE asaas_connections (
 id uuid PRIMARY KEY,
 academy_id uuid NOT NULL UNIQUE REFERENCES academies(id),
 environment text NOT NULL CHECK(environment IN ('sandbox','production')),
 state text NOT NULL CHECK(state IN ('creating','uncertain','configured')),
 encrypted_connection bytea,
 encrypted_response bytea,
 created_at timestamptz NOT NULL DEFAULT now()
);
-- +goose Down
DROP TABLE asaas_connections;
