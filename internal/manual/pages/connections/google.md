---
id: connections/google
title: Connect Google
summary: Google's official Workspace MCP servers and what the setup needs.
link: /settings/connections
kind: guide
see_also: connections/connect, failures/api_disabled
---
# Connect Google

Open this page: [{{ui:settings:shell.page.connections.name}}](/settings/connections)

Google is one tile in the directory. It connects through Google's official Workspace MCP servers: Gmail, Calendar, Drive, Docs, Sheets, Slides, Chat and Tasks, one connection each.

A personal Google account sets them up with Personal mode onboarding in the Google Cloud console: one page creates or picks the project, enables the APIs and MCP services, and creates a Web application OAuth client marked "Use this client for an AI-powered agent". No app verification and no consent-screen setup. Register the redirect URL Tofi shows under Authorized redirect URIs, then paste the Client ID and Secret. Each self-hosted Tofi uses its owner's own client; there is no shared client.

The services share one saved Google OAuth client: a person pastes it once, the server keeps it sealed, and a second Google service signs in with the same client.

If Google says an API is not enabled, the connection shows Setup needed with an Enable button. The button opens the Google page for that API in the right project. Both the product API and its MCP service must be enabled in the project that owns the OAuth client.

Gmail sending happens in Gmail: a Bot can create a draft there for the person to review and send. Google's MCP send tool needs a form confirmation Tofi does not answer yet.

A Bot never sees the client or the tokens.
