---
name: thoop/privacy
description: Load this when explaining or auditing what data leaves the user's machine.
related: thoop/overview, thoop/local-data
---

# Privacy

For Claude and Codex local MCP usage, the MCP server runs on the user's machine.
WHOOP access and refresh tokens and the thoop API key are stored in the OS
keyring.

Requests to WHOOP go through the thoop proxy server, so the access token, the
API key, and the WHOOP responses pass through it, as does the refresh token when
the access token is renewed. The proxy does not store tokens or WHOOP data.

Network calls happen only through the existing cache service and WHOOP/proxy
client path when data is stale or missing. Local SQLite remains the primary
data source.
