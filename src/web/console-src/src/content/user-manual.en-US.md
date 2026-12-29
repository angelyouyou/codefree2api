<!-- 由 scripts/build/sync-user-docs.py 从 docs/guides/user-manual.en-US.md 生成，请勿手工修改。 -->
# CodeFree 2API User Guide

This guide is for users of the desktop and command-line editions. It covers installation, startup, authorization, connecting clients, logs, and upgrades. For development and build instructions, see `README.md` in the repository root.

## 1. Install and start

CodeFree 2API runs a local gateway on `http://127.0.0.1:7864` by default. It listens on loopback only.

### 1.1 Windows desktop

1. Run `codefree2api_<version>_windows_<arch>_desktop_setup.exe` or the `.msi` installer. It installs per user and does not require administrator rights.
2. Alternatively, extract the desktop zip and double-click `codefree2api-server.exe`.
3. No console window appears. The tray icon is in the notification area. On Windows 11 it may be hidden under `^`; drag it onto the taskbar to keep it visible.
4. Right-click the tray icon to open the console, data folder, or log, check authorization status, toggle auto-start, or quit.

### 1.2 macOS app

1. Open the DMG, drag the app to Applications, and launch it. A menu bar icon appears and the browser opens the console.
2. Use the menu bar icon to open the page, data folder, log, or system settings, check authorization status, toggle auto-start, or quit.
3. If macOS blocks the app, open System Settings → Privacy & Security and click Open Anyway.

### 1.3 Command line

Extract the CLI archive and run `codefree2api-server` (or `codefree2api-server.exe` on Windows). It runs in the foreground; press `Ctrl+C` to stop.

```bash
./codefree2api-server --listen-addr 127.0.0.1:8080
./codefree2api-server --data-dir ~/cf2api-data
./codefree2api-server -version
./codefree2api-server -h
```

## 2. Open the console and authorize

Open `http://127.0.0.1:7864/console/` in a browser.

1. If CodeFree is already signed in on this machine and `import_local_auth: true` is set in `config.yaml`, local authorization is imported at startup.
2. Otherwise open Authorization in the console and click Sign in to CodeFree to complete the OAuth PKCE flow.
3. Authorization status is shown consistently in the console header, overview, authorization page, and desktop tray/menu bar.
4. Do not use the same authorization with the original CodeFree client at the same time. Refresh tokens are single-use; alternating refreshes will sign the other side out.

### 2.1 Environment-variable credentials

For servers or containers without a browser, set `CODEFREE_AUTH_MODE=environment` and provide:

| Variable | Purpose |
| --- | --- |
| `CODEFREE_ACCESS_TOKEN` | Required upstream access token |
| `CODEFREE_USER_ID` | Upstream user ID (usually required) |
| `CODEFREE_PROJECT_ID` | Upstream project ID (optional) |
| `CODEFREE_REFRESH_TOKEN` | Optional refresh token |
| `CODEFREE_ACCESS_TOKEN_EXPIRES_IN` | Optional remaining lifetime in seconds |

When environment credentials are usable, the console shows the status as authorized and does not write an auth file to the data directory.

## 3. Console map

The console supports Chinese/English UI and dark/light themes. The sidebar has three groups:

- **Monitoring**: Overview (service, authorization, concurrency, retention, quota, traffic, recent requests, model usage) and History (archived requests and responses).
- **API Testing**: Playground (chat completions, responses, streaming, image input).
- **Configuration**: Authorization, Models (catalog and aliases), Integrations (client setup commands and scripts), and Settings (automatic/fixed port switching on desktop).
- **About**: Click the info icon in the header or open the About page to see version, platform, build time, listen address, auth mode, and links to **User Guide** and **Release Notes**.

On first launch, the overview shows a three-step onboarding card: authorize, connect a client, send a first test message. It disappears after you use an action or dismiss it.

After upgrading, the console shows a one-time "What's new" dialog with the current version's release notes. Click View full release notes to open the Release Notes page.

## 4. Connect a client

| Protocol | Base URL | Client examples |
| --- | --- | --- |
| OpenAI Chat Completions / Responses | `http://127.0.0.1:7864/v1` | Codex, Cherry Studio, OpenAI-compatible IDE plugins |
| Anthropic Messages | `http://127.0.0.1:7864` | Claude Code and other Anthropic-compatible clients |

If `api_key` is configured, clients must send the same value as `Authorization: Bearer` (or `x-api-key` for Anthropic clients).

The Integrations page provides model lists and one-click setup commands. You can also use the scripts:

```bash
curl -fsS http://127.0.0.1:7864/setup.sh | sh        # macOS / Linux
```

```powershell
irm http://127.0.0.1:7864/setup.ps1 | iex            # Windows PowerShell
```

## 5. Data, logs, and self-check

| Platform | Default data directory |
| --- | --- |
| Windows | `%APPDATA%\codefree2api` |
| macOS | `~/Library/Application Support/codefree2api` |

The data directory contains auth data, `config.yaml`, `desktop.json`, the SQLite archive database, and `gateway.log`. Override it with `CODEFREE2API_DATA_DIR` or `--data-dir`.

Logs are written to `gateway.log` in the data directory (JSON lines, daily rotation). Desktop menus can open the log directly.

```bash
./codefree2api-server -version                  # binary version
curl -s http://127.0.0.1:7864/healthz           # process, database, authorization
curl -s http://127.0.0.1:7864/v1/models         # available models
./codefree2api-server -desktop-selftest         # desktop self-test (Windows)
```

## 6. Common configuration

Priority: command-line flags, environment variables, config file, defaults.

`config.yaml` is read from the data directory first, then the program directory. Windows packages include `config.yaml.example`.

| Variable | Purpose |
| --- | --- |
| `CODEFREE2API_DATA_DIR` | Data directory |
| `CODEFREE_AUTH_MODE` | `auto`, `oauth`, or `environment` |
| `CODEFREE_ACCESS_TOKEN` / `CODEFREE_USER_ID` | Environment credentials |
| `CODEFREE_SIGNING_SECRET` | Upstream signing secret; may be placed in `.env` |
| `CODEFREE_ENV_FILE` | Explicit `.env` file path |
| `CODEFREE2API_API_KEY` / `api_key` | Gateway API key; empty disables `/v1/*` auth |
| `LISTEN_ADDR` | Listen address; loopback only |
| `LOG_FILE` / `LOG_LEVEL` | Log path and level |
| `MAX_CONCURRENT` | Upstream concurrency limit |

Put the signing secret in `.env` (see `.env.example`); it is loaded at startup, and real environment variables take precedence.

## 7. Upgrade, uninstall, and data retention

- **Upgrade**: replace the CLI binary, install the new Windows package over the old one, or replace the macOS app. Authorization, configuration, and history in the data directory are preserved.
- **Uninstall**: remove the app from Settings → Apps on Windows or move it to Trash on macOS. Uninstalling does not delete the data directory; remove it manually if you want a full cleanup.
- After upgrading, the console shows a one-time What's new dialog. Full release notes are always available under About → Release Notes.

## 8. Security

- The gateway listens on loopback only; non-loopback addresses are rejected at startup. For remote access, place a reverse proxy on the same machine or use an SSH tunnel and add authentication at the proxy.
- The console and `/healthz` have no client authentication. Never expose the console directly to the public internet.
- Authorization tokens stay in the local data directory (except in environment mode). Do not share auth files, `.env`, or logs.
- Do not use the same authorization with both the original CodeFree client and this program.

## 9. FAQ

**The browser cannot open the console after startup.** Confirm the process is running and open `http://127.0.0.1:7864/console/`. If you changed the port, use the new port. Desktop users can switch to an automatic port in Settings.

**The port is already in use.** Stop the other process, or choose an automatic/other port in Settings. For the CLI, use `--listen-addr 127.0.0.1:<port>`.

**The tray or menu bar icon is missing.** On Windows 11 check the `^` overflow area. On macOS check whether the menu bar icon is hidden by the notch or third-party tools.

**The console says unauthorized even though environment variables are set.** Make sure `CODEFREE_ACCESS_TOKEN` is present in the environment that starts the program, and check `auth_status` at `/healthz`. In `environment` mode no browser login is needed.

**Authorization expired or requests fail.** Sign in again from Authorization, or update the access token in the environment. Check the system clock and network.

**How do I check the version?** See About, the console status area, or run `-version`. Release notes are on the Release Notes page and in the bundled `更新说明.txt` (`Update Notes` on Windows/macOS packages in Chinese).

## 10. Offline package documents

Release packages include offline text files for use without opening the console:

- `使用说明.txt` — plain-text Chinese version of this guide;
- `更新说明.txt` — release notes for the current version.

For more documentation and feedback, visit the project repository page.
