# Deep research

Server: `internal/app/research_mode.go`. Client: the composer's add menu (Deep research) writes `/research ` in front of the draft.

- A message is in research mode when `POST /api/conversations/{id}/messages` has `"mode":"research"` or its content starts with `/research` followed by the request (the prefix is removed before the message is stored). Unknown modes are 400 `invalid_mode`.
- The mode is stored in `message_modes` before any run of the message starts. Runs triggered by that message get the research guidance in their system prompt; no other run does.
- The guidance reuses existing tools: read the web-research Skill, post the plan with `ask_user_question` (Start, plus a free-text adjustment) and wait, research from the sources themselves, deliver a document artifact with a summary, a section per question, a citation per sourced claim and open questions, then a short chat summary with the link.
