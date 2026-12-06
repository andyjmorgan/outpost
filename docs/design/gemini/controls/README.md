# Gemini control mockups

Gemini supplies file targets, edit contents and plan steps that Outpost currently renders as generic tools. This proposal brings that information into the same compact controls used for Claude and Codex.

This is a design PR. The preview uses local, synthetic data and does not connect to a machine. It reuses the production command, diff, plan, web-search and icon-stack components. Read, find, text-search and MCP rows demonstrate proposed labels and summaries. The phone captures are responsive web mockups, not native iOS screenshots.

## Before and after

The four examples show the current adapter's output beside the proposed presentation. The input field names and empty edit result reflect observed Gemini events, with paths and contents replaced by small examples.

![Current and proposed Gemini controls in the light theme](comparison-light.png)

[Dark comparison](comparison-dark.png)

## Conversation

A run keeps its step count and icon stack. Expand it to see each action, then expand individual rows for file contents, matches, diffs or command output. Plans use the existing checklist. Commands keep their program icon, output and failure state.

![Completed conversation with an expanded edit and command](conversation-desktop.png)

<img src="conversation-phone-dark.png" width="390" alt="Working Gemini conversation on a phone, with distinct tool icons, a plan and command output">

[Light phone view](conversation-phone-light.png) · [Failed command on a phone](failed-phone.png)

## Icons

Keep the Gemini silhouette and introduce a blue-to-purple gradient. This is a proposed colour treatment of the existing path, not an official replacement asset. The study compares 16, 24 and 40 px sizes and places the mark beside Claude and Codex.

Actions use the shared icon vocabulary: eye for reads, folder search for finding files, text search for content search, file pen for edits, globe for the web and checklist for plans. Commands use their program's icon. An MCP server without an icon keeps the wrench.

![Gemini mark and action icon study in the dark theme](icons-dark.png)

[Light icon study](icons-light.png)

## Review the interactions

From the repository root:

```sh
cd web
npm ci
npm run dev
```

Open `http://localhost:5173/tests/gemini-controls.html`. No Outpost server, sign-in or CLI is needed. The page is a standalone Vite development entry and is not included in the shipped app.

- Switch between Conversation, Before & after and Icons.
- Select Working, Complete or Failed. Expand the command to compare output and exit status.
- Open a read, find, search or edit row. Fold and reopen the run with a pointer or keyboard.
- Switch themes and resize to phone width.

The elapsed time is fixed for review. The composer is a labelled placeholder. There are no simulated send, approval or task-stop actions.

## Implementation after design review

| Gemini data | Proposed presentation |
| --- | --- |
| `read_file`, `Path`, `StartLine`, `EndLine` | Read icon, file and line range, readable file content |
| File finding and text search | Distinct icons, pattern and directory, expandable matches |
| `edit_file` / `write_file`, ACP `diff` content | Existing file-change control with path, line counts and diff |
| `update_steps`, `steps[].title`, `steps[].status` | Existing plan control; map `title` to text and `done` to completed |
| `run_command`, `CommandLine`, `toolSummary`, output and exit code | Keep the existing command control and program icons |
| `search_web`, `query` | Existing web-search control |
| MCP tool identity | Server label and readable action; attach a server icon only when available |

Read, edit, plan, command, web-search and MCP shapes were observed in the investigation. The find and text-search examples express the desired UI; their native event payloads still need recorded fixtures. The web-search link and MCP result in this preview are illustrative data, not evidence that the CLI reports those result structures.

The adapter needs to preserve this information before the live UI can use it. Add recorded Gemini gallery fixtures and match the native iOS presentation in that implementation. Background task stopping, sub-agent canvases and permission modes are separate protocol work.

## Validation and captures

The normal web build excludes development entries, so type-check this preview separately:

```sh
cd web
npx tsc --project tests/tsconfig.gemini-controls.json
```

With Python Playwright and its Chromium browser installed, start Vite and run:

```sh
python tests/gemini-controls.py
```

The script checks row and run expansion, keyboard input, state changes, theme switching and page widths of 320, 375, 390, 768 and 1180 px. It checks for browser errors and backend/external requests, then captures the eight screenshots in this directory. Use `--url` for a different Vite port or `--browser` for an existing Chromium executable.

Repository validation: `gofmt -l cmd internal` was empty; `go vet ./...`, `go test ./...`, `npm run build` and all 305 web tests passed. The PostgreSQL integration tests require a scratch database and were not enabled.
