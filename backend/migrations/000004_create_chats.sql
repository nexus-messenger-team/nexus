-- +goose Up
CREATE TABLE chats
(
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_low_id  bigint      NOT NULL,
    user_high_id bigint      NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chats_direct_pair_order CHECK (user_low_id < user_high_id),
    CONSTRAINT chats_direct_pair_key UNIQUE (user_low_id, user_high_id)
);

CREATE TABLE chat_members
(
    chat_id bigint   NOT NULL REFERENCES chats (id) ON DELETE CASCADE,
    user_id bigint   NOT NULL REFERENCES users (id),
    slot    smallint NOT NULL CHECK (slot IN (1, 2)),
    PRIMARY KEY (chat_id, user_id),
    UNIQUE (chat_id, slot)
);

-- Оба участника должны существовать к моменту фиксации транзакции.
ALTER TABLE chats
    ADD CONSTRAINT chats_low_member_fkey FOREIGN KEY (id, user_low_id)
        REFERENCES chat_members (chat_id, user_id) DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT chats_high_member_fkey FOREIGN KEY (id, user_high_id)
        REFERENCES chat_members (chat_id, user_id) DEFERRABLE INITIALLY DEFERRED;

CREATE INDEX chat_members_user_id_idx ON chat_members (user_id, chat_id);

-- +goose Down
DROP TABLE chat_members, chats;
