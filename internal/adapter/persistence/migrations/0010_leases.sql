-- Leases on work one instance at a time does, such as probing: held by
-- an instance until it expires or the instance lets it go.
CREATE TABLE leases (
    name   TEXT PRIMARY KEY,
    holder TEXT NOT NULL,
    until  TIMESTAMPTZ NOT NULL
);
