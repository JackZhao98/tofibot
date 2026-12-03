# Telegram channel

Server: `internal/app/telegram.go`. Client: Settings > Chats > Telegram.

- The person makes a Telegram bot with BotFather and gives TOFI its token: `PUT /api/telegram {"token"}`. TOFI checks it with `getMe`, seals it with the workspace secret vault, and answers with a pairing code (128 random bits, valid 30 minutes) that the settings page opens as the deep link `t.me/<bot>?start=<code>`. 400 `telegram_token_rejected`, 502 `telegram_unreachable`.
- The first private-chat message `/start <code>` with the current code pairs that Telegram user. Five wrong codes withdraw the code. Only the paired user is accepted; anyone else gets no answer. `POST /api/telegram/pairing` issues a new code and unpairs. `DELETE /api/telegram` unlinks and forgets the token.
- Inbound: the paired user's text lands in the Primary Assistant's direct chat as an ordinary user message (client id `telegram-<update id>`, so a re-delivered update is not posted twice).
- Outbound: the Bot's replies to messages that came from Telegram are sent back to that chat, split at 4,000 characters. Nothing else leaves TOFI.
- One long poll (`getUpdates`, 25 s) per workspace, with backoff; it stops when the token is rejected. Errors never include the request URL, which carries the token.
- Groups, attachments, cards and approvals stay in TOFI in this version.
- Research mode is not available from Telegram: its plan card cannot be answered there.
