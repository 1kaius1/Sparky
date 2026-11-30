---
paths:
  - "internal/httpapi/**"
  - "internal/auth/**"
  - "internal/session/**"
  - "internal/rbac/**"
  - "internal/audit/**"
---

# HTTP, API and security rules

Loaded when working on handlers, auth, sessions, RBAC or audit code. For the
design behind these rules read the matching `ARCHITECTURE.md` sections: Request
Lifecycle, Error Handling (with its HTTP Status Code Conventions), Security
Considerations and Audit Log.

## API Conventions

- Style: REST
- Base path: `/api/v1` **[default - confirm or override]**
- Auth: session cookie for the browser/htmx frontend; bearer token for the
  agent-to-server WebSocket handshake (see `ARCHITECTURE.md` Protocol)
- Real-time updates: Server-Sent Events, not WebSocket, for the browser - see
  `PLANNING.md` Decisions Log for why
- Error response format:

```json
{
  "error": "human-readable message",
  "code": "MACHINE_READABLE_CODE",
  "request_id": "uuid"
}
```

- All responses include an `X-Request-ID` header for log correlation

Handler discipline:
- Handlers must be thin: parse, delegate, respond - no business logic and no
  database access in handlers
- Use appropriate HTTP status codes (see `ARCHITECTURE.md`); never return a 200 with
  an error body

## Security Considerations

- Validate and sanitize all user input before use - never trust request data
- CSRF protection in place for all state-changing endpoints
- CORS explicitly configured - never a wildcard (`*`) in production
- Security headers applied via middleware - never set them per-handler
- Rate limiting applied to all authentication endpoints
- Never expose raw database errors, stack traces, or internal paths to clients
- Use prepared statements / parameterized queries for all database access
- The break-glass credential must be hashed with Argon2id or bcrypt, stored where
  only the application process can read it - never store it plain or with weak
  hashing (MD5, SHA1)
- Follow the principle of least privilege for file permissions and process
  capabilities
- NEVER commit credentials, tokens, API keys, or secrets of any kind
