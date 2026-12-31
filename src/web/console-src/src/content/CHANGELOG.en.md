<!-- 由 scripts/build/sync-user-docs.py 从 CHANGELOG.en.md 生成，请勿手工修改。 -->
# Release Notes

This file records user-facing changes to CodeFree 2API. The version number stays in sync with the root `VERSION` file; the release gate checks that the current version has a matching section.

## [0.0.1.28] - 2026-12-31

### Fixed

- The desktop app now shows a system notice on repeated launch, explaining that another instance is already running (possibly started from the command line or an older build without menu bar/tray icons) and showing the console URL, instead of exiting silently.
- Added real system alert dialogs on macOS desktop builds (previously a no-op) and an informational dialog on Windows desktop builds.

## [0.0.1.27] - 2026-12-30

### Added

- Added a Feature overview at the start of User Guide to introduce the main capabilities before installation and usage steps.
- Streamlined User Guide by removing environment-variable credential mode and common configuration details that ordinary users do not need.
- Added Glossary and Document Revision History appendices to User Guide.

### Fixed

- The Help menu group in the console sidebar now opens by default, consistent with the other groups.

## [0.0.1.26] - 2026-12-30

### Added

- Added a Help menu group to the console with User Guide and Release Notes entries; the release notes page was moved there and now uses the Release Notes label.

## [0.0.1.25] - 2026-12-29

### Improved

- Removed the console User Guide page and first-run onboarding card. The About page now keeps a lightweight View updates entry; the user guide remains available in repository docs and bundled offline files.

## [0.0.1.23] - 2026-12-29

### Added

- The console now includes **User Guide** and **Release Notes** pages, reachable from the About page and dialog. They work offline.
- First-time users see a three-step onboarding card (authorize, connect a client, send a first test message). It is shown only until dismissed or completed.
- After upgrading, the console shows a one-time "What's new" notice for the current version.
- Release artifacts now include offline `使用说明.txt` (User Guide) and `更新说明.txt` (Update Notes) files for Windows desktop, Windows CLI, macOS app, and macOS CLI packages.

### Improved

- The console User Guide and release notes switch between Chinese and English with the interface language.
- Documentation synchronization, version section checks, and package inclusion checks are now part of repository gates and frontend tests, preventing docs from drifting from the program version.
- Fixed frontend automated tests for compatibility with CI localStorage implementations and release-version fixtures.

## [0.0.1.21] - 2026-12-29

### Fixed

- Fixed the macOS menu bar authorization status not refreshing after signing in or out from the console.
- Fixed the console showing environment-variable credentials as unauthorized or abnormal even when they are usable.
- Fixed startup import of an existing local authorization overwriting environment-variable credentials. Authorization decisions now come from a single source of truth shared by the UI and upstream requests.

## [0.0.1.20] - 2026-12-18

### Improved

- Redesigned the quota card on the overview page and restored the previous quota snapshot; upgrade history is now shown as a table.

## [0.0.1.19] - 2026-12-17

### Fixed

- Fixed the overview page showing zero quota when the upstream quota endpoint is degraded. When quota is unavailable, the console now explains that quota management is not available.

## [0.0.1.18] - 2026-12-16

### Improved

- Release notes are now generated from Git commits with categorized sections, artifact tables, verification instructions, and comparison links.
