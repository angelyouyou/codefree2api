<!-- 由 scripts/build/sync-user-docs.py 从 docs/guides/user-manual.en-US.md 生成，请勿手工修改。 -->
# CodeFree 2API User Guide

This guide is for users of the desktop and command-line editions. It covers installation, startup, authorization, connecting clients, logs, and upgrades. For development and build instructions, see `README.md` in the repository root.

## Feature overview

CodeFree 2API is a local gateway that turns CodeFree model access into standard APIs. Key features:

- **Multi-protocol API**: OpenAI Chat Completions, OpenAI Responses, and Anthropic Messages, with streaming and non-streaming calls.
- **Local authorization**: OAuth PKCE sign-in and automatic import from an existing local CodeFree login.
- **Models and integrations**: Model catalog and alias mapping, plus one-click client setup commands and scripts in the console.
- **API playground**: Test chat completions, responses, streaming, and image input directly in the console.
- **Request archive and monitoring**: Service, authorization, concurrency, quota, traffic, model usage, and archived requests and responses.
- **Desktop and CLI editions**: Windows tray app, macOS menu bar app, and command-line build with auto-start and live port switching.
- **Console experience**: Chinese/English UI, dark/light themes, and embedded User Guide and Release Notes.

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

1. If CodeFree is already signed in on this machine, local authorization is imported at startup.
2. Otherwise open Authorization in the console and click Sign in to CodeFree to complete the OAuth PKCE flow.
3. Authorization status is shown consistently in the console header, overview, authorization page, and desktop tray/menu bar.
4. Do not use the same authorization with the original CodeFree client at the same time. Refresh tokens are single-use; alternating refreshes will sign the other side out.

## 3. Console map

The console supports Chinese/English UI and dark/light themes. The sidebar has four groups:

- **Monitoring**: Overview (service, authorization, concurrency, retention, quota, traffic, recent requests, model usage) and History (archived requests and responses).
- **API Testing**: Playground (chat completions, responses, streaming, image input).
- **Configuration**: Authorization, Models (catalog and aliases), Integrations (client setup commands and scripts), and Settings (automatic/fixed port switching on desktop).
- **About**: Click the info icon in the header or open the About page to see version, platform, build time, listen address, auth mode, and a **View updates** entry for release notes.
- **Help**: **User Guide** (full manual) and **Release Notes** (changes by version).

After upgrading, the console shows a one-time "What's new" dialog with the current version's release notes. Click View updates to open the Release Notes page.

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

## 6. Upgrade, uninstall, and data retention

- **Upgrade**: replace the CLI binary, install the new Windows package over the old one, or replace the macOS app. Authorization, configuration, and history in the data directory are preserved.
- **Uninstall**: remove the app from Settings → Apps on Windows or move it to Trash on macOS. Uninstalling does not delete the data directory; remove it manually if you want a full cleanup.
- After upgrading, the console shows a one-time What's new dialog. Full release notes are always available under Help → Release Notes or About → View updates.

## 7. Security

- The gateway listens on loopback only; non-loopback addresses are rejected at startup. For remote access, place a reverse proxy on the same machine or use an SSH tunnel and add authentication at the proxy.
- The console and `/healthz` have no client authentication. Never expose the console directly to the public internet.
- Authorization tokens stay in the local data directory (except in environment mode). Do not share auth files, `.env`, or logs.
- Do not use the same authorization with both the original CodeFree client and this program.

## 8. FAQ

**The browser cannot open the console after startup.** Confirm the process is running and open `http://127.0.0.1:7864/console/`. If you changed the port, use the new port. Desktop users can switch to an automatic port in Settings.

**The port is already in use.** Stop the other process, or choose an automatic/other port in Settings. For the CLI, use `--listen-addr 127.0.0.1:<port>`.

**The tray or menu bar icon is missing.** On Windows 11 check the `^` overflow area. On macOS check whether the menu bar icon is hidden by the notch or third-party tools.

**Authorization expired or requests fail.** Sign in again from Authorization. Check the system clock and network.

**How do I check the version?** See About, the console status area, or run `-version`. Release notes are available under Help → Release Notes and in the bundled `更新说明.txt` (`Update Notes` on Windows/macOS packages in Chinese).

## 9. Offline package documents

Release packages include offline text files for use without opening the console:

- `使用说明.txt` — plain-text Chinese version of this guide;
- `更新说明.txt` — release notes for the current version.

For more documentation and feedback, visit the project repository page.

## Appendix A: Glossary

| No. | Abbreviation | Full Name | Chinese | Description |
| --- | --- | --- | --- | --- |
| 1 | API | Application Programming Interface | 应用程序编程接口 | HTTP interface contract between clients and the local gateway |
| 2 | CLI | Command-Line Interface | 命令行界面 | Foreground usage in a terminal without a desktop window |
| 3 | Gateway | Gateway | 本地网关 | Local service on `127.0.0.1` that translates standard API requests to the upstream service |
| 4 | Base URL | Base URL | 接口地址 | Base service address configured in clients |
| 5 | API Key | API Key | 接口密钥 | Key used by clients to authenticate against the local gateway |
| 6 | OAuth PKCE | OAuth 2.0 Proof Key for Code Exchange | 带代码交换证明的 OAuth 2.0 授权 | Web authorization flow for signing in to CodeFree |
| 7 | Access Token | Access Token | 访问令牌 | Short-lived credential used for upstream requests |
| 8 | Refresh Token | Refresh Token | 刷新令牌 | Credential used to obtain a new access token; single-use only |
| 9 | SSE | Server-Sent Events | 服务器发送事件 | Event-stream format for streaming responses |
| 10 | Chat Completions | OpenAI Chat Completions API | OpenAI 对话补全接口 | OpenAI-compatible chat completion protocol |
| 11 | Responses | OpenAI Responses API | OpenAI 响应接口 | OpenAI Responses-compatible protocol |
| 12 | Messages | Anthropic Messages API | Anthropic 消息接口 | Anthropic Claude-compatible message protocol |
| 13 | Console | Console | Web 控制台 | Browser UI for service status, authorization, models, and debugging |
| 14 | Tray | System Tray | 系统托盘 | Program icon and menu in the Windows notification area |
| 15 | Menu Bar | Menu Bar | 菜单栏 | Program icon and menu in the macOS menu bar |
| 16 | DMG | Apple Disk Image | macOS 磁盘映像 | Disk image installer format for the macOS desktop app |
| 17 | MSI | Microsoft Installer | Windows 安装包格式 | Windows installer package suitable for mass distribution |
| 18 | SQLite | SQLite | 嵌入式关系数据库 | Embedded single-file database for authorization, configuration, and archived requests |
| 19 | Archive | Archive | 请求留档 | Historical requests, responses, and usage available in the console |
| 20 | Health Check | Health Check | 健康检查 | Endpoint for checking service and authorization status (`/healthz`) |

## Appendix B: Document Revision History

| Version | Date | Revision |
| --- | --- | --- |
| v1.0 | 2026-12-29 | Initial document covering installation, authorization, console map, client setup, data and logs, upgrades, security, FAQ, and offline documents |
| v1.1 | 2026-12-30 | Updated menu documentation for the Help group and renamed Release Notes |
| v1.2 | 2026-12-30 | Added Feature overview; removed environment-variable credentials and common configuration; added Glossary and Document Revision History appendices |
