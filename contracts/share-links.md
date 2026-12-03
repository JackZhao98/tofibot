# Public share links

Server: `internal/app/share.go`. Client: the conversation menu (`ui/src/chat/HeaderMenus.tsx`) and Settings > Chats > Shared links.

- A share is a snapshot: the person's and the Bots' text (no attachments, tool calls, notes or memories), up to the last 500 messages, frozen when it is made. Later messages never appear.
- `GET /s/<token>` (single workspace) or `/s/<account id>/<token>` (account mode) serves it without sign-in; in account mode the gateway resolves the token through its own `share_index` table, so an unknown token is a 404 that starts no workspace. The token (144 random bits) is the only authorization. The page is rendered by the server, every character escaped, with `Content-Security-Policy: default-src 'none'`, `noindex`, `no-referrer`, `no-store`. Unknown and removed tokens are 404.
- `POST /api/conversations/{id}/shares` → 201 `{token, conversation_id, title, message_count, created_at, path}`; 409 `nothing_to_share`.
- `GET /api/shares[?conversation_id=]` → `{"shares":[...]}`. `DELETE /api/shares/{token}` → 204; the link stops working at once. Deleting the conversation deletes its shares.
