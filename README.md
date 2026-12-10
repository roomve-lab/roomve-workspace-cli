# wr — Roomve Workspace from the command line

`wr` lets you work with [Roomve Workspace](https://workspace.roomve.it) from a terminal: projects and their shared
folders, tasks (kept in sync with GitHub issues), the roadmap, the wiki, your temporary space and image generation.
Think of it as `gh` for Roomve.

It talks to the same service as Roomve MCP (`https://workspace.roomve.it/mcp`), so it can do what Claude can do
there, as you.

## Install

**macOS and Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/roomve-lab/roomve-workspace-cli/main/install.sh | sh
```

**Windows** (PowerShell)

```powershell
irm https://raw.githubusercontent.com/roomve-lab/roomve-workspace-cli/main/install.ps1 | iex
```

**With Go** (1.26 or newer)

```sh
go install github.com/roomve-lab/roomve-workspace-cli/cmd/wr@latest
```

You can also download the archive for your system from the
[releases](https://github.com/roomve-lab/roomve-workspace-cli/releases) and put `wr` somewhere in your `PATH`.

## Log in

```sh
wr login
```

A page opens in your browser: log in to Roomve if asked, press **Allow**, and go back to the terminal. `wr` renews
the access by itself.

On a computer without a browser (a server over SSH, CI), make a personal token on the
[Connect page](https://workspace.roomve.it/connect) (Roomve MCP card) and use it instead:

```sh
wr login --token rmcp_XXXXXXXX
echo "$ROOMVE_TOKEN" | wr login --with-token   # without leaving it in the shell history
```

or set `ROOMVE_TOKEN` in the environment, without saving anything. `wr auth status` shows who you are logged in
as; `wr logout` forgets the login (and ends a browser login on the server).

Your account must be allowed to use Roomve MCP (group `roomve-mcp-users`).

## Use

Pick the project you work on, so you don't need `--project` every time:

```sh
wr project list
wr project use Vespera
```

**Tasks**

```sh
wr task list                              # open tasks and the epics
wr task list --assignee me --status all
wr task view 104
wr task create -t "Fix the camera" -l bug -a me --due 2026-12-20
wr task create -t "Alpha plan" -F plan.md --issue-repo vespera-online   # also opens the GitHub issue
wr task edit 104 -E                       # edit the description in $EDITOR
wr task start 104                         # also: close, reopen, cancel
wr task comment 104 -b "Done in #23"
wr task issue orphans                     # GitHub issues without a task
```

**Roadmap and wiki**

```sh
wr epic list
wr epic create -t "Crafting" --start 2026-12-01 --due 2026-12-20
wr wiki list
wr wiki view 12
wr wiki edit 12 -E
wr wiki create -t "The city" -F city.md --parent World
```

**Shared folder of the project**

```sh
wr project files Assets
wr project upload chair.glb --to Assets/models/
wr project download Assets/models/chair.glb
wr project read Documents/gdd.md
echo "notes" | wr project write Documents/notes.md
wr project move Assets/old/chair.glb Assets/models
```

**Images and the temporary space** (files there are deleted after 7 days)

```sh
wr image generate "isometric pixel-art blacksmith forge, warm light" -n 2 --download
wr file upload sketch.png                 # to use it as a reference
wr image generate "same style, a tavern" --ref uploads/sketch.png
wr image edit images/forge.png "night, snow on the roof" -d
wr project push images/forge.png --to Art/concepts   # keep it in the project
wr file list -r
```

**Anything else**: every tool of Roomve MCP can be called directly, like `gh api`:

```sh
wr tool list
wr tool describe dist_status
wr tool call dist_status -f project=Vespera
wr tool call project_tasks -f status=all -F 'labels=["bug"]'
```

Add `--json` to any command for the raw answer. `wr <command> --help` explains every command and flag.

## Settings

| | |
|---|---|
| `~/.config/roomve/config.json` (Linux), `~/Library/Application Support/roomve/` (macOS), `%AppData%\roomve\` (Windows) | login and default project, readable only by you |
| `ROOMVE_TOKEN` | a personal token to use instead of the saved login |
| `ROOMVE_PROJECT` | the project to use when no `--project` is given |
| `ROOMVE_HOST` | another Roomve Workspace (default `workspace.roomve.it`) |
| `ROOMVE_CONFIG_DIR` | another folder for `config.json` |
| `WR_NO_BROWSER=1` | print the login page instead of opening it |

## Shell completion

```sh
wr completion bash > /etc/bash_completion.d/wr     # or zsh, fish, powershell: see wr completion --help
```

## Development

```sh
go test ./...
go build ./cmd/wr
```

Releases are built by GoReleaser when a `v*` tag is pushed (`.github/workflows/release.yml`).
