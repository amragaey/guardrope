#!/bin/sh
# Builds a release and uses it like a new user: install, block something, rewind,
# uninstall. Runs in a temporary home folder. Usage: sh test/install.sh
set -eu
cd "$(dirname "$0")/.."
./build.sh v0.0.0-test
dist=$PWD/dist script=$PWD/install.sh
tmp=$(mktemp -d)
trap 'sleep 1; rm -rf "$tmp"' EXIT # a background snapshot may still be finishing
export HOME="$tmp/home" CLAUDE_PROJECT_DIR="$tmp/project"
unset GUARDROPE_HOME GUARDROPE_BIN CLAUDE_CONFIG_DIR 2>/dev/null || true
mkdir -p "$HOME/.claude" "$CLAUDE_PROJECT_DIR/.claude"
cd "$CLAUDE_PROJECT_DIR"

fail() { echo "FAIL: $1" >&2; exit 1; }

# Git that is missing, or Apple's placeholder for it, which exists but fails.
mkdir "$tmp/nogit"; printf '#!/bin/sh\nexit 1\n' > "$tmp/nogit/git"; chmod +x "$tmp/nogit/git"
if PATH="$tmp/nogit:$PATH" GUARDROPE_URL="file://$dist" sh "$script" 2>"$tmp/said"; then fail "installed without a working git"; fi
grep -qE 'xcode-select --install|apt install git' "$tmp/said" || fail "it doesn't say how to get git"
[ ! -e "$HOME/.local" ] || fail "something was installed without git"

GUARDROPE_URL="file://$dist" sh "$script"
export PATH="$HOME/.local/bin:$PATH"
[ "$(guardrope version)" = "guardrope v0.0.0-test" ] || fail "the wrong version was installed"

# A damaged download must not replace the working program.
cp -r "$dist" "$tmp/bad"
for f in "$tmp"/bad/guardrope-*; do echo x >> "$f"; done
if GUARDROPE_URL="file://$tmp/bad" sh "$script" 2>/dev/null; then fail "a damaged download was installed"; fi
[ "$(guardrope version)" = "guardrope v0.0.0-test" ] || fail "a damaged download replaced the program"

# Settings with odd spacing and a hook of the user's own.
odd='{ "model":"opus",
	"hooks": {"PreToolUse": [ {"matcher":"Bash","hooks":[{"type":"command","command":"true"}]} ]}}'
printf '%s' "$odd" | tee .claude/settings.local.json > "$HOME/.claude/settings.json"
printf '%s' "$odd" > "$tmp/before"

printf 'one\n' > code.txt; printf 'mine\n' > notes.txt; printf 'KEY=1\n' > .env
git init -q; git add .; git -c user.name=t -c user.email=t@example.invalid commit -qm start

guardrope install
grep -q '"command": "true"' .claude/settings.local.json || fail "the user's own hook is gone"

# Send events to the exact command that install wrote.
hook() {
  printf '{"session_id":"s","cwd":"%s","hook_event_name":"%s",%s}' "$PWD" "$1" "$2" |
    python3 -c '
import json, subprocess, sys
hooks = json.load(open(".claude/settings.local.json"))["hooks"]
event = sys.stdin.read()
h = hooks[json.loads(event)["hook_event_name"]][-1]["hooks"][0]
sys.exit(subprocess.run([h["command"], *h["args"]], input=event, text=True).returncode)'
}
hook UserPromptSubmit '"prompt":"Fix the code"'
i=0; while [ -z "$(ls "$HOME"/.guardrope/snapshots/*/ready 2>/dev/null)" ]; do
  i=$((i + 1)); [ $i -lt 100 ] || fail "no first snapshot after 10 seconds"; sleep 0.1
done

write='"tool_name":"Write","tool_use_id":"t1","tool_input":{"file_path":"'$PWD'/code.txt","content":"broken"}'
hook PreToolUse "$write"
echo broken > code.txt
hook PostToolUse "$write,\"tool_response\":{}"
echo "edited by hand" >> notes.txt

env='"tool_name":"Write","tool_use_id":"t2","tool_input":{"file_path":"'$PWD'/.env","content":"KEY=2"}'
hook PreToolUse "$env" | grep -q '"permissionDecision": *"deny"' || fail "writing .env was not blocked"
guardrope report | grep -q '\.env' || fail "the report doesn't list the block"

guardrope rewind --start --yes
[ "$(cat code.txt)" = one ] || fail "the agent's change was not undone"
[ "$(tail -1 notes.txt)" = "edited by hand" ] || fail "the user's own edit is gone"

guardrope uninstall
cmp .claude/settings.local.json "$tmp/before" || fail "the project settings changed"
guardrope install --global
cmp -s "$HOME/.claude/settings.json" "$tmp/before" && fail "the global install did nothing"
guardrope uninstall --global
cmp "$HOME/.claude/settings.json" "$tmp/before" || fail "the global settings changed"
echo "OK: installed, blocked, rewound and uninstalled; settings are exactly as before"
