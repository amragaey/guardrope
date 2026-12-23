package text

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// testCmd is the part of checkCmd that runs tests, not builds or linters.
	testCmd = regexp.MustCompile(`\b(?:test|tests|jest|vitest|mocha|ava|playwright|pytest|unittest|rspec|phpunit|nextest|gradlew?|mvn|make|just)\b`)
	// Each pattern captures a number of passing tests, except goPass.
	passCount = []*regexp.Regexp{
		regexp.MustCompile(`(?m)^.*?\b(\d+) passed\b`),                                    // jest, vitest, pytest, cargo, playwright
		regexp.MustCompile(`(?m)^(?:#|ℹ) pass (\d+)`),                                     // node --test
		regexp.MustCompile(`(?m)^\s*(\d+) passing\b`),                                     // mocha
		regexp.MustCompile(`Executed (\d+) tests?, with 0 failures`),                      // XCTest
		regexp.MustCompile(`(?s)\bRan (\d+) tests? in .*\n\s*OK\b`),                       // unittest
		regexp.MustCompile(`\b(\d+) examples?, 0 failures`),                               // rspec
		regexp.MustCompile(`Tests run: (\d+), Failures: 0, Errors: 0`),                    // maven
		regexp.MustCompile(`\bOK \((\d+) tests?`),                                         // phpunit
		regexp.MustCompile(`Test run with (\d+) tests? (?:in \d+ suites? )?passed after`), // Swift Testing
	}
	jestTests = regexp.MustCompile(`(?m)^\s*Tests:?\s.*?\b(\d+) passed\b`) // not "Test Suites: 2 passed"
	goPass    = regexp.MustCompile(`(?m)^ok\s+\S+\s+(?:[\d.]+s|\(cached\))`)
	readOnly  = regexp.MustCompile(`^(?:ls|cat|head|tail|grep|egrep|rg|wc|pwd|echo|printf|sort|uniq|cut|tr|jq|which|date|sleep|cd|true|test|\[|stat|file|du|df|diff|tree|basename|dirname|realpath|nl|ps|` +
		`git\s+(?:status|log|diff|show|blame|rev-parse|ls-files|remote|grep))(?:\s|$)`)
)

// Passed returns the number of passing tests a test command reported. It
// returns 0 unless success is visible, for example when output was cut short.
func Passed(cmd, out string) int {
	check, ok := Check(cmd)
	if !ok || !testCmd.MatchString(check) || ReportsFailure(out) {
		return 0
	}
	out = ansi.ReplaceAllString(out, "")
	if m := jestTests.FindStringSubmatch(out); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	for _, re := range passCount {
		total := 0
		for _, m := range re.FindAllStringSubmatch(out, -1) {
			n, _ := strconv.Atoi(m[1])
			total += n
		}
		if total > 0 {
			return total
		}
	}
	return len(goPass.FindAllString(out, -1)) // Go counts packages
}

// ReadOnly reports whether a command certainly changes no files.
func ReadOnly(cmd string) bool {
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "`") || Writes(cmd) {
		return false
	}
	for _, s := range Segments(cmd) {
		b := bare(s.Text)
		if !readOnly.MatchString(b) || strings.Contains(unquote(redirect.ReplaceAllString(b, "")), ">") || strings.Contains(b, "--output") {
			return false
		}
		for _, m := range writeTo.FindAllStringSubmatch(unquote(b), -1) { // /tmp counts too: it may be the project
			if !strings.HasPrefix(m[1], "/dev/") {
				return false
			}
		}
	}
	return true
}
