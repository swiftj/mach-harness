package commandenv

import (
	"regexp"
	"strings"
)

// networkRe matches a refused download or an unreachable network, in each tool's own words.
var networkRe = regexp.MustCompile(`(?i)` + strings.Join([]string{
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
}, "|"))

// NetworkHint is a plain hint when a failed command's output shows a refused download or an unreachable network; "" when
// it does not. A station adds it to the failure it reports; it changes no outcome.
func NetworkHint(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if !networkRe.MatchString(line) {
			continue
		}
		quoted := []rune(strings.Join(strings.Fields(line), " "))
		if len(quoted) > 160 {
			quoted = quoted[:160]
		}
		return "MACH: a package download was refused or the network could not be reached (the output says: \"" + string(quoted) + "\"). " +
			"The cache was not the cause. When Claude Code runs in a sandbox, its network rules are set in Claude Code's own " +
			"settings, which MACH does not and will not change: allow the package registry there, then run this step again."
	}
	return ""
}
