package commandenv

// A refused network, in each tool's own words (NETWORK_PATTERNS and network_hint in command_env.py).

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// NetworkPatterns is NETWORK_PATTERNS, as Python writes them. They are matched with IGNORECASE.
var NetworkPatterns = []string{
	// npm, pnpm, Yarn, Playwright, Cypress (Node.js)
	`getaddrinfo (?:ENOTFOUND|EAI_AGAIN)`, `\bE(?:NOTFOUND|AI_AGAIN)\b`, `connect EPERM`, `network request to \S+ failed`,
	`problem related to network connectivity`, `ERR_PNPM_META_FETCH_FAIL`, `trouble with your network connection`,
	`tunneling socket could not be established`, `Failed to download .*(?:browser|chromium|firefox|webkit)`,
	`Cypress (?:App|binary) could not be downloaded`,
	// pip, Poetry, uv
	`NewConnectionError`, `Failed to establish a new connection`, `Max retries exceeded with url`, `ProxyError`,
	`Tunnel connection failed`, `Could not fetch URL`, `error sending request for url`, `dns error`, `failed to lookup address information`,
	// Gradle, Maven, Cargo, Go, Bundler, Composer, NuGet
	`UnknownHostException`, `Could not transfer artifact`, `Could not GET '`, `Couldn't resolve host name`, `spurious network error`,
	`dial tcp`, `Could not fetch specs from`, `Could not reach host`, `curl error 6`, `Unable to load the service index for source`,
	`\bNU1301\b`,
	// the operating system's words
	`Could not resolve host`, `Temporary failure in name resolution`, `Name or service not known`, `nodename nor servname provided`,
	`Network is unreachable`, `No such host is known`, `no such host`,
}

// networkRes are the patterns as Go matches them. A Python \b (Unicode words) at either end is taken off the
// pattern and checked by hand in networkSearch; each such pattern matches one fixed text at a given start.
type networkRe struct {
	re           *regexp.Regexp
	startB, endB bool
}

var networkRes = func() []networkRe {
	var out []networkRe
	for _, pattern := range NetworkPatterns {
		item := networkRe{}
		if strings.HasPrefix(pattern, `\b`) {
			item.startB, pattern = true, pattern[2:]
		}
		if strings.HasSuffix(pattern, `\b`) {
			item.endB, pattern = true, pattern[:len(pattern)-2]
		}
		item.re = regexp.MustCompile(pyRe(pattern, true))
		out = append(out, item)
	}
	return out
}()

// wordAt says whether the character that ends just before i (before) or starts at i (!before) is a word character.
func wordAt(s string, i int, before bool) bool {
	if before {
		if i == 0 {
			return false
		}
		r, _ := utf8.DecodeLastRuneInString(s[:i])
		return isWord(r)
	}
	if i >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return isWord(r)
}

// networkSearch is bool(NETWORK_RE.search(line)).
func networkSearch(line string) bool {
	for _, item := range networkRes {
		if !item.startB && !item.endB {
			if item.re.MatchString(line) {
				return true
			}
			continue
		}
		for pos := 0; pos <= len(line); {
			loc := item.re.FindStringIndex(line[pos:])
			if loc == nil {
				break
			}
			start, end := pos+loc[0], pos+loc[1]
			// \b before a pattern that starts with a word character: the character before is not one; likewise after.
			if (!item.startB || !wordAt(line, start, true)) && (!item.endB || !wordAt(line, end, false)) {
				return true
			}
			_, w := utf8.DecodeRuneInString(line[start:])
			if w == 0 {
				w = 1
			}
			pos = start + w
		}
	}
	return false
}

// NetworkHint is network_hint(): a plain hint when a failed command's output shows a refused download or an
// unreachable network; "" where Python returns None.
func NetworkHint(output string) string {
	for _, line := range splitlines(output) {
		if networkSearch(line) {
			quoted := firstRunes(strings.Join(fields(line), " "), 160)
			return "MACH: a package download was refused or the network could not be reached (the output says: \"" + quoted + "\"). " +
				"The cache was not the cause. When Claude Code runs in a sandbox, its network rules are set in Claude Code's own " +
				"settings, which MACH does not and will not change: allow the package registry there, then run this step again."
		}
	}
	return ""
}
