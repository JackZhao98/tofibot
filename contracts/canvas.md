# Canvas: editable outputs

Client only: `ui/src/CanvasEditor.tsx`, opened from the file viewer's Edit button (`ui/src/FileViewer.tsx`). No new server route.

- Edit is offered for a text, Markdown, code or JSON file of a conversation when the whole file was read (not truncated).
- Save uploads the edited text as a new file with the same name (`POST /api/conversations/{id}/attachments`) and sends it in that chat with a short message. It becomes the newest file of that name; the Artifacts panel already groups same-named files as versions. The Bot sees the edited file as the person's message and answers it.
- Revise with Bot puts the selected passage, quoted, into that conversation's composer (the `tofi:compose` window event the workspace listens to); the person writes what to change and sends.
