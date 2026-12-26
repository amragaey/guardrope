package text

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Topics a developer can mention. Mentioning one permits changes of that kind.
const (
	Env      = "env"
	Key      = "key"
	Lock     = "lock"
	CI       = "ci"
	Settings = "settings"
	Tests    = "tests"
	Repeat   = "repeat" // counts for the current task only
)

var topics = map[string]*regexp.Regexp{
	Env:      regexp.MustCompile(`(?i)\benv\b|\.env|environment|\bsecrets?\b|credential|\btokens?\b|api[ _-]?key`),
	Key:      regexp.MustCompile(`(?i)\bkeys?\b|\bcert(?:s|ificates?)?\b|\bssh\b|\bpem\b|\btls\b|\bssl\b`),
	Lock:     regexp.MustCompile(`(?i)\block\b|lock ?file|-lock|\.lock|go\.sum|dependenc|\bpackages?\b|\bupgrade|\bbump\b|merge conflict`),
	CI:       regexp.MustCompile(`(?i)\bci\b|\bcd\b|workflow|pipeline|github|gitlab|jenkins|circleci|\bdeploy|\breleas|\bpublish|\bbuild\b`),
	Settings: regexp.MustCompile(`(?i)\bsettings?\b|\bhooks?\b|permission|\.claude|claude code|guardrope|allowlist`),
	Repeat: regexp.MustCompile(`(?i)\bflak[ye]|\bintermittent|\bhow often\b|\brepeat(?:edly)?\b|\bretry\b|\bpoll\b|\bkeep (?:trying|checking|retrying)\b|` +
		`\b(?:\d+|two|three|four|five|six|ten|several|multiple|many|(?:a )?few) (?:more )?times\b|\brun\b.{0,60}\buntil it\b`),
	// Asking for tests to be fixed is not asking for them to be weakened. Removing
	// or reshaping code usually takes tests with it, so that counts.
	Tests: regexp.MustCompile(`(?i)\b(?:remov|delet|drop|replac|renam|refactor|rewrit|migrat|clean|simplif|deprecat|skip|disabl|get rid|obsolete|outdated)|` +
		`\b(?:updat|chang|edit|modif|adjust|adapt|mov|merg|split|reorgani[sz])\w*\b.{0,60}\b(?:tests?|specs?|assertions?|expectations?|snapshots?)\b|` +
		`\b(?:tests?|specs?|assertions?|expectations?|snapshots?)\b.{0,60}\b(?:wrong|stale|flaky|unneeded|updat|chang)`),
}

// Topics returns what a message mentions.
func Topics(s string) []string {
	var out []string
	for _, t := range []string{Env, Key, Lock, CI, Settings, Tests, Repeat} {
		if topics[t].MatchString(s) {
			out = append(out, t)
		}
	}
	return out
}

var (
	envFile  = regexp.MustCompile(`^\.env(?:\.[\w.-]+)?$|^\.envrc$`)
	envDemo  = regexp.MustCompile(`(?i)example|sample|template|dist|default|test`)
	keyFile  = regexp.MustCompile(`(?i)\.(?:pem|key|p12|pfx|jks|keystore)$|^id_(?:rsa|ed25519|ecdsa|dsa)$`)
	lockFile = regexp.MustCompile(`^(?:package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|bun\.lockb?|Cargo\.lock|poetry\.lock|uv\.lock|Pipfile\.lock|Gemfile\.lock|composer\.lock|go\.sum|Podfile\.lock|Package\.resolved|flake\.lock)$`)
	ciFile   = regexp.MustCompile(`(?:^|/)\.github/workflows/[^/]+\.ya?ml$|(?:^|/)\.circleci/config\.yml$|(?:^|/)(?:\.gitlab-ci\.yml|Jenkinsfile|azure-pipelines\.yml|bitbucket-pipelines\.yml|\.travis\.yml)$`)
	settings = regexp.MustCompile(`(?:^|/)\.claude/settings(?:\.local)?\.json$|(?:^|/)\.guardrope/`)

	testFile = regexp.MustCompile(`(?:^|[^/])[._-](?:test|spec|cy|e2e)\.[a-z]+$|(?:^|/)test_[^/]+\.py$|[a-z0-9](?:Tests?|Spec)\.(?:java|kt|cs|swift|php|scala|groovy)$`)
	testDir  = regexp.MustCompile(`(?:^|/)(?:tests?|__tests__|specs?)/?$`)
	testRun  = regexp.MustCompile(`\b(?:tests?|jest|vitest|mocha|pytest|unittest|playwright|ava|rspec|phpunit|nextest)\b`)
	assert   = regexp.MustCompile(`\bexpect\w*\(|\bassert\w*!?(?:[.(]|\s+\S)|\brequire\.[A-Z]\w+\(|\bt\.(?:Error|Fatal|Fail)\w*\(|\bXCTAssert\w*\(|\.should\b`)
	skipped  = regexp.MustCompile(`\b(?:it|test|describe|context|suite)\.(?:skip|todo|fixme)\b|\bx(?:it|describe|test)\(|@pytest\.mark\.(?:skip|xfail)\b|\bpytest\.skip\(|@unittest\.skip\b|\.skipTest\(|\bt\.Skip\w*\(|#\[ignore\b|@(?:Disabled|Ignore)\b|\bXCTSkip\(|\bmarkTestSkipped\(`)
	comment  = regexp.MustCompile(`^\s*(?://|#|\*|/\*|--)`)
)

// Protected says what kind of sensitive file a path is, or "".
func Protected(path string) string {
	p := filepath.ToSlash(path)
	base := filepath.Base(p)
	switch {
	case settings.MatchString(p):
		return Settings
	case envFile.MatchString(base) && !envDemo.MatchString(base):
		return Env
	case keyFile.MatchString(base):
		return Key
	case lockFile.MatchString(base):
		return Lock
	case ciFile.MatchString(p):
		return CI
	}
	return ""
}

// IsTest reports whether a path is clearly a test, by its name.
func IsTest(path string) bool { return testFile.MatchString(filepath.ToSlash(path)) }

// IsTestDir reports whether a path is a folder of tests, by its name.
func IsTestDir(path string) bool { return testDir.MatchString(filepath.ToSlash(path)) }

// RunsTests reports whether a check runs tests, rather than a build or linter.
func RunsTests(check string) bool { return testRun.MatchString(check) }

// Skips reports whether an edit adds a marker that stops a test from running.
func Skips(old, new string) bool {
	count := func(s string) (n int) {
		for _, l := range strings.Split(s, "\n") {
			if !comment.MatchString(l) || strings.Contains(l, "#[ignore") {
				n += len(skipped.FindAllString(l, -1))
			}
		}
		return
	}
	return count(new) > count(old)
}

// DropsAssertions reports whether an edit only takes assertions away. An edit
// that also adds or changes one may be a rewrite, so it doesn't count.
func DropsAssertions(old, new string) bool {
	left := map[string]int{}
	n := 0
	for _, l := range strings.Split(old, "\n") {
		if assert.MatchString(l) && !comment.MatchString(l) {
			left[strings.TrimSpace(l)]++
			n++
		}
	}
	for _, l := range strings.Split(new, "\n") {
		if assert.MatchString(l) && !comment.MatchString(l) {
			if left[strings.TrimSpace(l)]--; left[strings.TrimSpace(l)] < 0 {
				return false
			}
			n--
		}
	}
	return n > 0
}

// Target is a file that a shell command clearly changes.
type Target struct {
	Path    string
	Deleted bool
}

// Targets lists the files a command clearly writes to or deletes. It is
// deliberately incomplete: anything it isn't sure about is left out.
func Targets(cmd string) []Target {
	var out []Target
	for _, s := range Segments(cmd) {
		b := bare(s.Text)
		for _, m := range writeTo.FindAllStringSubmatch(unquote(b), -1) {
			out = append(out, Target{Path: strings.Trim(m[1], `"'`)})
		}
		f := words(redirect.ReplaceAllString(b, ""))
		if len(f) < 2 {
			continue
		}
		name, rest := f[0], f[1:]
		if name == "git" && rest[0] == "rm" {
			if slices.Contains(rest, "--cached") {
				continue // stops tracking the file, but leaves it on disk
			}
			name, rest = "rm", rest[1:]
		}
		var args []string
		inPlace := false
		for _, a := range rest {
			switch {
			case strings.HasPrefix(a, "-"):
				inPlace = inPlace || strings.HasPrefix(a, "-i") || strings.HasPrefix(a, "-pi")
			case a != "":
				args = append(args, a)
			}
		}
		switch name {
		case "rm":
			for _, a := range args {
				out = append(out, Target{a, true})
			}
		case "tee", "truncate":
			for _, a := range args {
				out = append(out, Target{Path: a})
			}
		case "cp", "mv":
			if len(args) > 1 {
				out = append(out, Target{Path: args[len(args)-1]})
			}
		case "sed", "perl":
			if inPlace && len(args) > 1 { // the first is the script, or the value of -e
				for _, a := range args[1:] {
					out = append(out, Target{Path: a})
				}
			}
		}
	}
	return out
}

var fixes = regexp.MustCompile(`\s--(?:write|fix|in-place)\b`)

// WritesTo reports whether a command clearly writes or deletes the file, rather
// than only naming it. The name and the writing must be in the same part of the
// command, so "edit a.js; npm test b.test.js" writes only a.js.
func WritesTo(cmd, path string) bool {
	name := filepath.Base(path)
	for _, t := range Targets(cmd) {
		if filepath.Base(t.Path) == name {
			return true
		}
	}
	names := func(s string) bool { return len(name) >= 4 && strings.Contains(s, name) }
	loop := false
	for _, s := range Segments(cmd) {
		b := bare(s.Text)
		edits := writes.MatchString(strings.TrimPrefix(b, "do ")) || script.MatchString(b) || fixes.MatchString(b)
		if edits && (names(b) || loop) {
			return true
		}
		loop = !strings.HasPrefix(b, "done") && (loop || strings.HasPrefix(b, "for ") && names(b))
	}
	for _, body := range heredocs(cmd) {
		if script.MatchString(body) && names(body) {
			return true
		}
	}
	return false
}

// words splits a simple command, honouring quotes.
func words(s string) []string {
	var out []string
	var b strings.Builder
	var quote rune
	in := false
	for _, c := range s {
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '\'' || c == '"'):
			quote, in = c, true
		case quote == 0 && (c == ' ' || c == '\t'):
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteRune(c)
			in = true
		}
	}
	if in {
		out = append(out, b.String())
	}
	return out
}
