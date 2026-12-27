-- +goose Up
CREATE TABLE messages
(
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    chat_id    bigint      NOT NULL REFERENCES chats (id) ON DELETE CASCADE,
    sender_id  bigint      NOT NULL,
    text       text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    CONSTRAINT messages_sender_member_fkey FOREIGN KEY (chat_id, sender_id)
        REFERENCES chat_members (chat_id, user_id)
);

CREATE INDEX messages_chat_id_id_idx ON messages (chat_id, id);

-- +goose Down
DROP TABLE messages;
