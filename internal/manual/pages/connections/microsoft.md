---
id: connections/microsoft
title: Connect Microsoft 365
summary: Microsoft's official Work IQ MCP server, and who it cannot sign in.
link: /settings/connections
kind: guide
see_also: connections/connect, connections/google
---
# Connect Microsoft 365

Open this page: [{{ui:settings:shell.page.connections.name}}](/settings/connections)

Microsoft 365 is one tile in the directory. It connects through Microsoft's official Work IQ MCP server, one consolidated endpoint for Outlook mail and calendar, OneDrive and SharePoint documents, Teams and Planner.

It is a work-or-school service only. The tenant must be enabled for Work IQ, a tenant administrator must consent to the delegated WorkIQAgent.Ask permission, and calls are billed to the tenant in Copilot Credits. A person registers their own Microsoft Entra app in their tenant (single tenant, Web redirect URI set to the callback Tofi shows, a client secret), then enters the Directory (tenant) ID, the Application (client) ID and the secret value. Each self-hosted Tofi uses its owner's own app registration; there is no shared client.

A personal Microsoft account (Outlook.com, personal OneDrive) cannot use Work IQ: there is no tenant to enable, consent or bill. Microsoft's official route for personal accounts is the Microsoft Graph API with delegated permissions such as Mail.Read, Calendars.Read and Files.Read, which is an API and not an MCP server, so Tofi has no preset for it. A self-hosted Graph-backed MCP server can still be added through the custom connection path.

Changes follow tenant policy, which blocks them until an administrator allows them. Tofi's own approvals still gate every write a Bot attempts.

A Bot never sees the client secret or the tokens.
