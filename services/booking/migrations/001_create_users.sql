CREATE TABLE users (
    id uuid PRIMARY KEY,
    email text NOT NULL UNIQUE,
    role text NOT NULL CHECK (role IN ('admin', 'user')),
    created_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO users (id, email, role) VALUES
    ('00000000-0000-4000-8000-000000000001', 'admin@example.test', 'admin'),
    ('00000000-0000-4000-8000-000000000002', 'user@example.test', 'user');
