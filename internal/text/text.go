// Package text reads commands and their output.
package text

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
)

// Hash returns a short fingerprint.
func Hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// Short trims text to n characters on one line.
func Short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

// Segment is one simple command within a shell line.
type Segment struct {
	Text  string
	Piped bool // it receives the previous segment's output
}

// Segments splits a shell line on ; & | and newlines, respecting quotes.
// It is a reader for classification, not a full shell parser.
func Segments(cmd string) []Segment {
	var out []Segment
	var b strings.Builder
	var quote rune
	piped, esc := false, false
	flush := func(nextPiped bool) {
		if s := strings.TrimSpace(b.String()); s != "" {
			out = append(out, Segment{s, piped})
		}
		b.Reset()
		piped = nextPiped
	}
	rs := []rune(dropHeredocs(cmd))
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case esc:
			esc = false
			b.WriteRune(c)
		case c == '\\' && quote != '\'':
			esc = true
			b.WriteRune(c)
		case quote != 0:
			if c == quote {
				quote = 0
			}
			b.WriteRune(c)
		case c == '\'' || c == '"':
			quote = c
			b.WriteRune(c)
		case c == '&' && ((i > 0 && rs[i-1] == '>') || (i+1 < len(rs) && rs[i+1] == '>')):
			b.WriteRune(c) // part of a redirect such as 2>&1
		case c == '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				i++
				flush(false)
			} else {
				flush(true)
			}
		case c == ';' || c == '&' || c == '\n':
			flush(false)
		default:
			b.WriteRune(c)
		}
	}
	flush(false)
	return out
}

var (
	prefix = regexp.MustCompile(`^(?:[A-Za-z_]\w*=\S*\s+|(?:time|command|env|sudo|nice)\s+)+`)
	// checkCmd matches commands whose output says whether the code works.
	checkCmd = regexp.MustCompile(`^(?:(?:npm|pnpm|yarn|bun)\s+(?:run\s+)?(?:test|build|lint|typecheck|type-check|check)\b|` +
		`(?:npx\s+|pnpm\s+exec\s+|yarn\s+|bunx\s+|\./node_modules/\.bin/)?(?:jest|vitest|mocha|tsc|eslint|playwright|ava)(?:\s|$)|` +
		`(?:python3?\s+-m\s+|uv\s+run\s+|poetry\s+run\s+)?(?:pytest|unittest|mypy|ruff)(?:\s|$)|` +
		`cargo\s+(?:test|build|check|clippy|nextest)\b|go\s+(?:test|build|vet)\b|swift\s+(?:test|build)\b|xcodebuild\b|` +
		`(?:make|just)(?:\s+(?:test|check|build|lint)\b|\s*$)|node\s+--test\b|(?:\./)?gradlew?\b|mvn\b|dotnet\s+(?:test|build)\b|` +
		`(?:bundle\s+exec\s+)?(?:rspec|rake\s+test)\b|(?:\./vendor/bin/)?phpunit\b)`)
	redirect = regexp.MustCompile(`\s*(?:\d|&)?>{1,2}\s*(?:&\d|\S+)`)
	failText = regexp.MustCompile(`(?m)\b[1-9]\d* (?:failed|failing|failures?|errors?)\b|\bFAILED\b|^\s*(?:--- )?FAIL\b|` +
		`^(?:#|ℹ) fail [1-9]|Traceback \(most recent|npm (?:ERR!|error)|error TS\d+|^error(?:\[E\d+\])?:|BUILD FAILED|^\s*✖ .*\(\d+(?:\.\d+)?ms\)|^\s*AssertionError\b`)
	writes  = regexp.MustCompile(`^(?:sed\s+(?:\S+\s+)*?-[a-zA-Z]*i|perl\s+-\S*i|tee\b|mv\b|cp\b|rm\b|patch\b|git\s+(?:checkout|restore|reset|stash|apply|revert|cherry-pick|merge|pull)\b)`)
	writeTo = regexp.MustCompile(`(?:^|[^&>=-])>{1,2}\s*([^\s&>|;]+)`)
	script  = regexp.MustCompile(`write_text|writeFile|\bopen\([^)]*,\s*['"][wa]`)
)

var heredoc = regexp.MustCompile(`<<-?\s*['"]?([A-Za-z_]\w*)['"]?`)

// dropHeredocs removes heredoc bodies: they are data, not commands.
func dropHeredocs(cmd string) string {
	if !strings.Contains(cmd, "<<") {
		return cmd
	}
	var out []string
	end := ""
	for _, l := range strings.Split(cmd, "\n") {
		if end != "" {
			if strings.TrimSpace(l) == end {
				end = ""
			}
			continue
		}
		out = append(out, l)
		if m := heredoc.FindStringSubmatch(l); m != nil {
			end = m[1]
		}
	}
	return strings.Join(out, "\n")
}

// heredocs returns the bodies that dropHeredocs removes.
func heredocs(cmd string) (bodies []string) {
	var body []string
	end := ""
	for _, l := range strings.Split(cmd, "\n") {
		if end == "" {
			if m := heredoc.FindStringSubmatch(l); m != nil {
				end, body = m[1], nil
			}
		} else if strings.TrimSpace(l) == end {
			bodies, end = append(bodies, strings.Join(body, "\n")), ""
		} else {
			body = append(body, l)
		}
	}
	return bodies
}

var quoted = regexp.MustCompile(`(>\s*)?("(?:[^"\\]|\\.)*"|'[^']*')`)

// unquote blanks quoted text, so "a > b" is not taken for a redirect, but
// keeps a quoted redirect target.
func unquote(s string) string {
	return quoted.ReplaceAllStringFunc(s, func(q string) string {
		if strings.HasPrefix(q, ">") {
			return q
		}
		return "Q"
	})
}

func bare(s string) string { return prefix.ReplaceAllString(s, "") }

// Check returns the test, build or lint command inside cmd, without output
// filters, so "npm test | tail -5" and "npm test 2>&1" count as the same check.
func Check(cmd string) (string, bool) {
	for _, s := range Segments(cmd) {
		if b := bare(s.Text); checkCmd.MatchString(b) {
			return strings.Join(strings.Fields(redirect.ReplaceAllString(b, "")), " "), true
		}
	}
	return "", false
}

// ReportsFailure says whether a check's output describes failures.
// It matters because "npm test | tail" exits 0 even when tests fail.
func ReportsFailure(out string) bool { return failText.MatchString(ansi.ReplaceAllString(out, "")) }

var waits = regexp.MustCompile(`^(?:do\s+)?sleep\s`)

// Waits reports whether a command pauses before doing its work.
func Waits(cmd string) bool {
	segs := Segments(cmd)
	for i, s := range segs {
		if i < len(segs)-1 && waits.MatchString(bare(s.Text)) {
			return true
		}
	}
	return false
}

// Writes reports whether a command clearly edits files. When unsure, it says no.
func Writes(cmd string) bool {
	for _, s := range Segments(cmd) {
		b := bare(s.Text)
		if writes.MatchString(b) || script.MatchString(b) {
			return true
		}
		for _, m := range writeTo.FindAllStringSubmatch(unquote(b), -1) {
			if t := strings.Trim(m[1], `"'`); !strings.HasPrefix(t, "/dev/") && !strings.HasPrefix(t, "/tmp/") {
				return true
			}
		}
	}
	return false
}

// Runs reports whether cmd starts the named program with one of the given
// subcommands, at any position in the line.
func Runs(cmd, program string, subs ...string) bool {
	for _, s := range Segments(cmd) {
		f := strings.Fields(bare(s.Text))
		if len(f) < 2 || filepath.Base(strings.Trim(f[0], `"'`)) != program {
			continue
		}
		for _, sub := range subs {
			if strings.Trim(f[1], `"'`) == sub {
				return true
			}
		}
	}
	return false
}

var (
	ansi  = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	noise = []struct {
		re *regexp.Regexp
		to string
	}{
		{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d(?::\d\d)?(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?`), "<time>"},
		{regexp.MustCompile(`\b\d\d:\d\d:\d\d(?:[.,]\d+)?\b`), "<time>"},
		{regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`), "<addr>"},
		{regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`), "<id>"},
		{regexp.MustCompile(`(?:/private)?(?:/var/folders|/tmp)/\S+`), "<tmp>"},
		// Timings: decimals with a unit, any milliseconds, or "in 3s" and "(3s)".
		// A bare "3 seconds" stays, because it may be the value under test.
		{regexp.MustCompile(`\b\d+\.\d+\s?(?:ms|s|sec|secs|seconds)\b`), "<dur>"},
		{regexp.MustCompile(`\b\d+\s?ms\b`), "<dur>"},
		{regexp.MustCompile(`(?i)\b(in|took|duration:?|time:?)\s+\d+(?:\.\d+)?\s?(?:s|sec|secs|seconds|m|min)\b`), "$1 <dur>"},
		{regexp.MustCompile(`\(\d+(?:\.\d+)?\s?s\)`), "(<dur>)"},
		{regexp.MustCompile(`duration_ms:?\s+[\d.]+`), "duration_ms <dur>"},
		// Line numbers.
		{regexp.MustCompile(`(\.[A-Za-z]\w*):\d+(?::\d+)?`), "$1:<line>"},
		{regexp.MustCompile(`(\.[A-Za-z]\w*)\(\d+(?:,\d+)?\)`), "$1(<line>)"},
		{regexp.MustCompile(`(?i)\bline \d+`), "line <line>"},
		{regexp.MustCompile(`^\s*>?\s*\d+\s*\|`), "<line> |"},
		{regexp.MustCompile(`(?i)\b(pid|process)[ :=]+\d+`), "$1 <pid>"},
		{regexp.MustCompile(`\[\d+ characters truncated\]`), "[truncated]"},
	}
	errorLine = regexp.MustCompile(`(?i)error|fail|assert|expected|received|actual|exception|panic|cannot|not found|no such|denied|refused|✗|✕|×|not ok|^\s*E\s`)
)

// Error reduces output to a fingerprint and one readable line. Noise is
// removed but values are kept: "9 failed" and "3 failed" differ.
func Error(out string) (fingerprint, excerpt string) {
	var all, errs []string
	for _, l := range strings.Split(ansi.ReplaceAllString(out, ""), "\n") {
		n := l
		for _, x := range noise {
			n = x.re.ReplaceAllString(n, x.to)
		}
		if n = strings.Join(strings.Fields(n), " "); n == "" || strings.HasPrefix(n, "Exit code ") {
			continue
		}
		all = append(all, n)
		if errorLine.MatchString(n) {
			errs = append(errs, n)
			if excerpt == "" {
				excerpt = Short(l, 160)
			}
		}
	}
	if len(errs) == 0 {
		errs = all
		if len(all) > 0 {
			excerpt = Short(all[len(all)-1], 160)
		}
	}
	if len(errs) == 0 {
		return "", "" // nothing to compare, so never treated as "the same error"
	}
	return Hash(strings.Join(errs, "\n")), excerpt
}
