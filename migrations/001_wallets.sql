BEGIN;

CREATE TYPE wallet_type AS ENUM ('Savings', 'Credit Card', 'Crypto Wallet');

CREATE TABLE user_wallet (
    id serial PRIMARY KEY,
    user_id integer NOT NULL,
    user_name varchar(255) NOT NULL,
    wallet_name varchar(255) NOT NULL,
    wallet_type wallet_type NOT NULL,
    balance decimal(10, 2) NOT NULL,
    created_at timestamp NOT NULL DEFAULT (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
);

CREATE INDEX user_wallet_user_id_id_idx ON user_wallet (user_id, id);

COMMIT;
