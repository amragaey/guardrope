# Installing Guardrope

Needs Git and Claude Code, on macOS or Linux (on Linux the tests pass, but no live session has been tried).

## Get the program

**Script.** Downloads the latest release, checks its SHA-256, and puts one file in `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/amragaey/guardrope/main/install.sh | sh
```

Set `GUARDROPE_BIN` to use another folder.

If your terminal doesn't find `guardrope`, add the folder to your PATH, or use the full path. For zsh, the default on a Mac:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc && source ~/.zshrc
```

**Go 1.27 or later:**

```bash
go install github.com/amragaey/guardrope/cmd/guardrope@latest
```

**From source:**

```bash
git clone https://github.com/amragaey/guardrope && cd guardrope
go build -o ~/.local/bin/guardrope ./cmd/guardrope
```

## Turn it on

```bash
guardrope install            # this project: .claude/settings.local.json
guardrope install --global   # every project: ~/.claude/settings.json
```

Start a new Claude Code session afterwards. `guardrope status` shows whether it's on.

## Update

Run the script again. The hooks point at the program's path, so nothing else changes. If you move the program, run `guardrope install` again.

## Remove

```bash
guardrope uninstall            # add --global if you installed it that way
rm ~/.local/bin/guardrope
```

Uninstalling restores your settings. The log and snapshots stay in `~/.guardrope`; delete that folder once you're sure you won't want to rewind.
