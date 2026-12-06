# Cloud Harness for iOS

A native SwiftUI client for a host running `cloud-harness serve`. The agent, its
tools and the workspace stay on the host; the app talks to the HTTP API in
[docs/api.md](../docs/api.md) and follows runs over SSE.

## What it does

- Connect to a host by address and HTTP token. The token is stored in the Keychain.
- List, search, create, archive and delete sessions; pick a workspace from the host's roots.
- Chat with streamed replies, Markdown rendering and tool-call details.
- Approve or deny tool calls, answer questions, extend a budget, stop a run.
- Choose the model and approval mode per message.
- Settings: model services (add, edit, delete, detect and refresh models, connection test,
  enabled and default models), role routing, model usage, and stats with doctor checks.

The memory center, Skills, MCP, the task center, the terminal, browser takeover and files remain in the Web UI and the macOS app.

## Host setup

The phone must be able to reach the host, so listen on a non-loopback address.
That requires a token of at least 16 characters:

```bash
cloud-harness serve --addr 0.0.0.0:19421 --http-token "$(openssl rand -hex 24)"
```

Enter `http://<host-ip>:19421` and the token in the app. An address without a
scheme uses HTTP for loopback, LAN, Tailscale and `.local` hosts and HTTPS for
any other host; `http://` to a public host asks for confirmation first. The API is plain HTTP;
on an untrusted network put it behind a VPN such as Tailscale or an HTTPS
reverse proxy, and enter the `https://` address instead.

## Build

Requires Xcode 16 or newer; the app targets iOS 17.

```bash
open ios/CloudHarness.xcodeproj   # run the CloudHarness scheme
scripts/test-ios.sh               # unit tests on an available simulator
```

To install on a device, select your team under Signing & Capabilities and change
the bundle identifier if `com.cloudharness.ios` is taken.

To try it without a model key, start `web/scripts/demo-provider.py` and point the
host at it as described in [web/README.md](../web/README.md); the simulator
reaches the Mac at `127.0.0.1`.
