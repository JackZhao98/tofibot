# Edit and resend, regenerate

Server: `internal/app/message_revise.go`. Client: `ui/src/chat/ReviseStrip.tsx`. Direct chats only (groups later). Branching a conversation is not built: a Bot has one direct chat.

## Rules

- Only the newest exchange: the newest user message and the runs it triggered.
- Its runs must have ended (`completed`, `done`, `failed`, `interrupted`, `cancelled`).
- Its runs must have acted only inside the chat: every tool call is on the read-only list (`revisableTools`), no memory was saved from them, and they started no run in another conversation. Otherwise the answer is `has_effects`: a revision would repeat an email, a schedule or a purchase. Send a new message instead.
- Superseded rows move from `messages` to `superseded_messages`. No reader of `messages` (context, summaries, search and its index, notifications, review evidence) sees them. Each moved message sends an `inbox` event with `state: "withdrawn"`, so open clients drop it.

## Requests

| Request | Answer |
|---|---|
| `GET /api/conversations/{id}/revise` | `{"message_id","edit","regenerate"}`; each is `ok` or a reason: `not_direct_chat`, `run_active`, `has_effects`, `nothing_to_revise`. |
| `POST /api/conversations/{id}/messages/{mid}/edit` | Body as a sent message (`content`, `client_message_id`, `attachment_ids`). Moves the exchange out, then posts the new text through the ordinary send path; the answer is the send answer. 409 with a reason code above or `not_latest`. |
| `POST /api/conversations/{id}/regenerate` | Moves the answer out and queues a new run for the same user message (parent: the newest run of the family). 201 with the run. |
| `GET /api/conversations/{id}/revisions` | `{"revisions":[{"id","reason":"edited"|"regenerated","replaced_by","superseded_at","messages":[...]}]}`. `replaced_by` is the new user message after an edit and the kept user message after a regenerate. |
