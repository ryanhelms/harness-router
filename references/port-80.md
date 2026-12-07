# Local service and port 80

Use `harness-router start` for a manual daemon. It records the active port and URL in `~/.harness-router/runtime.json`. Use `harness-router ui` to obtain an authenticated browser session. A browser bookmark can use the plain localhost URL while the session cookie is valid.

Install auto-start using `harness-router service install`. Add `--port-80` to request the short host URL. Inspect `service status` after installation. `service uninstall` removes the registration.

- **macOS** uses a per-user LaunchAgent. The socket configuration requests `127.0.0.1:80` from launchd. System policy may require an administrator-managed socket or an explicitly approved loopback-only pf redirect from port 80 to a stable higher port. Ordinary manual launches use a free port when a direct privileged bind fails.
- **Linux** uses systemd socket activation where available. A system-managed socket can own `127.0.0.1:80` while the service runs as the intended user. For standalone use, an administrator may grant only the bind capability with `sudo setcap 'cap_net_bind_service=+ep' /absolute/path/to/harness-router`. Replacing a binary can remove that capability.
- **Windows** uses a per-user scheduled task. If HTTP.sys, IIS or another process occupies port 80, the router chooses a free loopback port. Read the actual URL from `status`.

Keep downstream and private engine listeners on the local machine. On Linux and macOS, service managers may have a different environment from an interactive shell. Keep the router's credentials in its private state directory when the service needs them.
