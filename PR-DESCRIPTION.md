# PR-B: human take-over of the live session-browser preview

## Research / product conventions

Confirmed against the research baseline plus current official/public documentation:

- **Claude cloud browser**: the documented flow is explicit and lease-like: open the browser panel, select **Take control**, complete the sensitive step, then select **Hand back to Claude**. Claude cannot use the browser while the user is in control, and control is also handed back when the panel closes or a time limit expires. Claude can still see what is entered and which pages remain open, with only best-effort hiding of secrets. Source: <https://support.claude.com/en/articles/18442783-use-the-cloud-browser-in-claude>
- **ChatGPT/Codex cloud browser or desktop**: current docs show a visible “Codex has control” state beside **Take over**, with **Return control** when the user is done. Source: <https://learn.chatgpt.com/docs/browser.md>
- **Manus cloud browser**: official docs describe real-time watching, explicit **Take Over** for verification/sensitive steps, then handing control back so Manus can continue. Source: <https://www.manus.im/docs/features/cloud-browser>
- **Browserbase Live View**: live view is an interactive window for watching, clicking, typing, and scrolling; read-only embedding is implemented by disabling input (`pointer-events: none`), while interactive mode intentionally allows input. Live URLs are credentials and must not become unauthenticated long-lived access. Source: <https://docs.browserbase.com/platform/browser/observability/session-live-view>
- **Open-source implementation references**: the research document identifies Skyvern and Steel as the closest implementation references: narrow server-side input validation, explicit control owner, lossy live frames, and object-contain/DPR-aware coordinate mapping. Browser Use-style raw CDP exposure to the web client is explicitly not followed.

This PR follows that established interaction model rather than inventing a new one: unmistakable owner state (“Agent 正在控制” / “你正在控制”), explicit **接管控制** and **交还给 Agent** actions, automatic release on dialog close/disconnect/token failure/heartbeat timeout, and agent-side browser mutation paused while the user owns the lease.

## Summary

- Adds explicit human control leases to the session browser. The preview shows **Agent 正在控制** by default, offers **接管控制** only for a live ready HTTP(S) page, switches to **你正在控制** while leased, and provides **交还给 Agent**.
- Adds authenticated batched input delivery at `POST /v1/sessions/{id}/browser/input`. Pointer movement/clicks/drag, wheel scrolling, non-printable keys, printable text, paste, and completed CJK compositions are forwarded to the same Chromium target through a reusable backend input executor.
- Pauses agent-initiated browser mutation while the user holds the lease. Agent `browser_navigate` fails with `你正在控制，Agent 暂停操作`; screenshots and live frames remain observational. Operator navigation remains available, but requires the lease token once a lease exists.
- Implements object-fit/DPR-aware coordinate conversion in viewport DIP/CSS pixels. Letterbox hits do not become remote clicks; drag release/movement at the edge is explicitly clamped only after a drag has begun inside the page.
- Fixes the restart empty state without a migration: frame subscriptions no longer start Chromium, the frontend subscribes only when status reports a live real page, and the placeholder is now `输入网址，例如 https://example.com` instead of `http://localhost:3000`. A service restart therefore shows a clear empty state rather than a blank page masquerading as localhost. No last-URL persistence was needed, so this PR adds no migration (028 is already used by #75; the next free number would be 029).
- Keeps the #73 sharpness contract unchanged: CDP screencast remains 1280×800 viewport metadata, JPEG quality 80, and separate viewport/image dimensions.

## API changes

- `GET /v1/sessions/{id}/browser` now includes `control: {owner}` and, while leased, `control.expires_at`; it never echoes the control token.
- `POST /v1/sessions/{id}/browser/control/acquire` atomically acquires the single user lease and returns `{owner:"user", control_token, expires_at}`. It does not start Chromium and fails on the empty/inactive state.
- `POST /v1/sessions/{id}/browser/control/heartbeat` accepts `{control_token}` and renews the 12 second lease; the web UI heartbeats every 5 seconds.
- `POST /v1/sessions/{id}/browser/control/release` accepts `{control_token}` and hands back to the agent. It is fail-closed/idempotent so stale tokens cannot strand the lease.
- `POST /v1/sessions/{id}/browser/input` accepts `{control_token, events:[...]}` and returns `{accepted:n}`. Event types are `mouse_move`, `mouse_down`, `mouse_up`, `wheel`, `key_down`, `key_up`, and `text`.
- `POST /v1/sessions/{id}/browser/navigate` accepts optional `control_token`; it is required when a human lease is active.
- `GET /v1/sessions/{id}/browser/frames` is unchanged in event shape but no longer starts Chromium just because a preview opened.

Full validation limits and examples are documented in `docs/api.md`.

## Security and privacy notes

- The web client never receives the DevTools WebSocket URL, port, target id, or a generic CDP invocation channel. The backend chooses only `Input.dispatchMouseEvent`, `Input.dispatchKeyEvent`, or `Input.insertText` after whitelist validation.
- Unknown event types, unknown or irrelevant fields, arbitrary CDP method/parameter fields, out-of-range coordinates, invalid buttons/modifier bits/click counts, oversized keys/text, and excessive wheel deltas are rejected before any part of a batch is dispatched.
- Control tokens are random 256-bit values kept in memory, returned only once at acquire time, and compared by hash. They are not written to SQLite or logs. Lease expiry, explicit hand-back, dialog close, disconnect/heartbeat loss, and stale-token use all fail closed.
- Typed text, passwords, paste contents, and clipboard contents are not logged or persisted. They exist only in the request body and the in-memory CDP dispatch path.
- No new public port or WebSocket live plane was added; input/control use the existing authenticated `/v1` HTTP surface with bearer, Host, Origin, content-type, and body-size checks.
- Full IME composition (`Input.imeSetComposition`) and native OS/browser chrome (file pickers, permission bubbles, native select popups) remain out of scope; CDP screencast is viewport-only. Paste and completed CJK composition text are supported through `Input.insertText`.

## Test plan

Backend:

- `go vet ./...`
- `go test ./... -count=1`
- `go test -race ./internal/browser ./internal/transport ./internal/tools ./internal/agent -count=1`
- `golangci-lint run ./...`
- `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...` when network/module availability permits

Targeted backend coverage added here:

- strict input JSON validation and rejection of CDP-shaped/unknown fields (`internal/browser/input_test.go`)
- fake-CDP verification of exact mouse/key/text/wheel dispatch order and parameters, with no partial dispatch for invalid batches (`internal/browser/chromium_test.go`)
- atomic acquire race, heartbeat timeout, invalid-token fail-closed behavior, user-vs-agent navigation ownership, input lease enforcement, and no-start frame subscription (`internal/browser/manager_test.go`)
- authenticated transport shapes for acquire/heartbeat/release/input and lease pause behavior (`internal/transport/browser_test.go`)

Frontend:

- `npm run lint`
- `npm test`
- `npm run build`
- `npm run check:dist`

Targeted frontend coverage added here:

- object-contain letterbox and DPR=1/DPR=2 coordinate mapping, encoded-image-vs-viewport distinction, drag clamping, and wheel delta normalization (`web/scripts/test-browser-input.ts`)
- empty state does not call `/browser/frames` or show a fake `localhost:3000` page; Take control/Hand back state transitions and mapped click events (`web/scripts/test-browser-preview.tsx`)

Manual screenshots are stored outside the repository in `/workspace/browser-take-control-shots/`:

- `01-preview-empty-state.png`
- `02-agent-in-control.png`
- `03-user-in-control.png`
- `04-user-click-or-type.png`
- `05-hand-back.png`
- `06-dark-user-control.png`
