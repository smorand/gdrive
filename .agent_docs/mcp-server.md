# MCP Server Documentation

## Overview

The MCP (Model Context Protocol) HTTP Streamable server exposes Google Drive operations as 21 MCP tools for AI agents. It runs as a `gdrive mcp` subcommand and deploys to Cloud Run.

## Architecture

```
Client (AI Agent)
    │
    ▼ HTTP + Bearer Token
┌─────────────────────────────────────────┐
│  HTTP Mux                               │
│  ├── GET /health (no auth)              │
│  ├── GET /.well-known/oauth-*           │
│  ├── POST /oauth/register               │
│  ├── GET /oauth/authorize               │
│  ├── GET /oauth/callback                │
│  ├── POST /oauth/token                  │
│  └── /mcp (auth middleware)             │
│       └── StreamableHTTP Server         │
│            └── MCP Tools (21)           │
└─────────────────────────────────────────┘
```

## Package Structure

- `internal/mcp/server.go` - Server core, HTTP mux, auth middleware, health endpoint
- `internal/mcp/oauth2.go` - OAuth2 authorization server (RFC 8414/9728/7591, PKCE S256)
- `internal/mcp/tools.go` - All 21 MCP tools (read + write)
- `internal/cli/mcp.go` - Cobra CLI subcommand

## MCP Tools (21 total)

**Annotations.** Every tool carries explicit MCP annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`). Reads (search, list, info, URLs, content, activity, revisions, permissions list, `ping`) are marked read only, so MCP clients can run them without asking. Writes that keep data (`drive_rename`, `drive_move`, `drive_copy`, `drive_folder_create`, `drive_create_upload_url`) are non destructive; `drive_delete` and `drive_permissions_update` are destructive. A test fails if a tool lacks the expected hints.

### Read Tools (registered via `RegisterReadTools`)

| Tool | Description | Key Inputs |
|------|-------------|------------|
| `drive_search` | Search files across Drive | `query`, `fileTypes`, `parentId`, `maxResults` |
| `drive_folder_list` | List folder contents | `folderId` |
| `drive_file_info` | Get file metadata with path | `fileId` |
| `drive_download_url` | Get signed download URL | `fileId` |
| `drive_export_url` | Get export URL for Workspace files | `fileId`, `format` |
| `drive_activity_changes` | List recent changes | `maxResults` |
| `drive_activity_deleted` | List trashed files | `daysBack`, `maxResults` |
| `drive_activity_history` | Query Drive Activity API | `daysBack`, `maxResults` (cap 200) |
| `drive_file_revisions` | List file revision history | `fileId` |
| `drive_read_content` | Read file content as text | `fileId` |
| `drive_list_recent` | List recent files with sort/pagination | `orderBy`, `pageSize`, `pageToken` |
| `drive_download_content` | Download raw content as base64 | `fileId`, `exportMimeType` |

### Write Tools (registered via `RegisterWriteTools`)

| Tool | Description | Key Inputs |
|------|-------------|------------|
| `drive_delete` | Move file to trash | `fileId` |
| `drive_rename` | Rename a file | `fileId`, `newName` |
| `drive_move` | Move file to folder | `fileId`, `targetFolderId` |
| `drive_copy` | Copy a file | `fileId`, `targetFolderId`, `newName` |
| `drive_folder_create` | Create a folder | `parentFolderId`, `name` |
| `drive_permissions_list` | List permissions | `fileId` |
| `drive_permissions_update` | Add/remove permissions | `fileId`, `action`, `type`, `role`, `email`, `permissionId` |
| `drive_create_upload_url` | Get resumable upload URL | `folderId`, `fileName`, `mimeType` |

Plus `ping` (registered in server.go).

## New Tools Details

### drive_read_content

Reads file content as text. For Google Workspace files (Docs, Sheets, Slides), exports to text-friendly formats (plain text, CSV). For regular text files, returns content directly. Content capped at 1MB.

**Response**: `{ fileId, mimeType, content, truncated }`

Export mapping:
- Google Docs → text/plain
- Google Sheets → text/csv
- Google Slides → text/plain

### drive_list_recent

Lists recent files sorted by specified order with pagination support.

**Parameters**:
- `orderBy`: `"recency"` (default), `"lastModified"`, or `"lastModifiedByMe"`
- `pageSize`: max files per page (default: 10)
- `pageToken`: pagination token from previous response

**Response**: `{ files: [...], nextPageToken }`

### drive_download_content

Downloads raw binary content as base64-encoded string. For Google Workspace files, `exportMimeType` determines the output format (defaults to `text/plain`).

**Response**: `{ fileId, mimeType, data (base64), size }`

## Key Design Decisions

- **ID-only parameters**: All tools use Google Drive IDs, no path resolution
- **Signed URLs**: `drive_download_url`, `drive_export_url`, `drive_create_upload_url` return URLs with embedded access tokens
- **Direct content**: `drive_read_content` and `drive_download_content` return content directly (text or base64)
- **Soft delete only**: `drive_delete` trashes files, no permanent deletion
- **Per-request auth**: Each request creates its own Drive client from context-injected token
- **Activity cap**: `drive_activity_history` hard caps at 200 results to prevent Cloud Run timeout
- **Content cap**: `drive_read_content` caps at 1MB to prevent memory issues

## Auth Flow

1. Client discovers OAuth metadata via `/.well-known/oauth-protected-resource/mcp` (or `/.well-known/oauth-protected-resource` for legacy clients)
2. Client registers dynamically via `POST /oauth/register`
3. Client starts authorization via `GET /oauth/authorize` (PKCE S256 required)
4. User authenticates with Google OAuth
5. Server receives callback, exchanges code, stores tokens
6. Client exchanges authorization code for access token via `POST /oauth/token`
7. Client uses Bearer token for all MCP requests

## Configuration

### CLI Flags (with environment variable fallbacks)

| Flag | Env Var | Default | Description |
|------|---------|---------|-------------|
| `--port` | `PORT` | 8080 | Server port |
| `--host` | `HOST` | 0.0.0.0 | Server host |
| `--base-url` | `BASE_URL` | http://localhost:{port} | External base URL |
| `--secret-name` | `SECRET_NAME` | - | GCP Secret Manager secret name |
| `--secret-project` | `SECRET_PROJECT` | - | GCP project ID |
| `--vault-addr` | `VAULT_ADDR` | - | HashiCorp Vault address |
| `--vault-token` | `VAULT_TOKEN` | - | Vault authentication token |
| `--vault-secret-path` | `VAULT_SECRET_PATH` | - | Vault KV v2 secret path |
| `--credential-file` | `CREDENTIAL_FILE` | - | Local OAuth credentials file |

### Credential Loading Priority

1. **GCP Secret Manager** (Cloud Run): `SECRET_NAME` + `SECRET_PROJECT`
2. **HashiCorp Vault** (VPS): `VAULT_ADDR` + `VAULT_TOKEN` + `VAULT_SECRET_PATH`
3. **Local file**: `CREDENTIAL_FILE` or `credentials.json` / `google_credentials.json`

### Logging

- `ENVIRONMENT=prd` → JSON format (slog)
- Otherwise → text format
- `LOG_LEVEL` → debug/info/warn/error (default: info)

## Helper Functions in tools.go

- `getDriveService(ctx)` - Creates authenticated Drive service from context (overridable for tests)
- `getActivityService(ctx)` - Creates authenticated Activity service from context (overridable for tests)
- `toolResult(data)` - JSON-marshals data into MCP CallToolResult
- `logToolCall(name, start, result, err)` - Logs tool execution with duration
- `detectMimeType(filename)` - Auto-detects MIME type from file extension

## Testing

E2E tests use a mock Google Drive API server (`mock_drive_test.go`) with:
- `driveServiceOverride` / `activityServiceOverride` for dependency injection
- `httptest.Server` simulating Drive API endpoints
- `option.WithEndpoint()` + `option.WithoutAuthentication()` redirecting API calls to mock
- JSON-RPC `tools/call` messages via `HandleMessage()` for tool invocation
