//go:build unix

package verify

import (
	"testing"

	"mach/internal/testkit"
)

// A whole scenario, as a verifier writes it: a shell driver of a dozen lines against the app MACH starts, captured,
// recorded from its folder, and the verdict.
const cartDriver = `set -e
mach verify do http GET /cart --name cart-before > /dev/null
added=$(mach verify do http POST /cart --json-body '{"item": 42}' --expect-status 201 --what "the item is added")
mach verify do expect "the cart says it holds one item" --text "$added" --field count --equals 1
mach verify do http GET /cart --expect-text '"items":[42]' --what "the cart lists item 42" > /dev/null
code=$(mach verify do http POST /cart --json-body '{}' --print status)
mach verify do expect "an add without an item is refused" --held "$([ "$code" = 400 ] && echo yes || echo no)"
mach verify do run --expect-exit 0 -- sh -c 'echo the shop is open'
mach verify do note "checked with item 42"
`

func TestAShellDriverCapturesAScenarioAgainstTheApp(t *testing.T) {
	testkit.NeedsPython(t)
	f := apiTicket(t)
	recipe, _, _ := f.servedRecipe(30, 0)
	f.configure(map[string]any{"run": recipe})
	f.start()
	f.driver("AC-01", cartDriver)
	done := f.ok("capture", ticket, "AC-01")
	check := done["checks"].([]any)[0].(map[string]any)
	if check["status"] != "CAPTURED" {
		t.Fatal(f.read(f.ev(checksDir, "AC-01", runLog)))
	}
	eq(t, join(strs(check["files"])), join([]string{"checks/AC-01/01-post-cart.http", "checks/AC-01/02-get-cart.http", "checks/AC-01/03-post-cart.http",
		"checks/AC-01/04-sh.log", "checks/AC-01/cart-before.http", "checks/AC-01/exit-codes.json", "checks/AC-01/observed.txt", "checks/AC-01/run.log"}))
	post := f.read(f.ev(checksDir, "AC-01", "01-post-cart.http"))
	has(t, post, "### AC-01\nPOST http://127.0.0.1:")
	has(t, post, "Content-Type: application/json\n\n{\"item\": 42}\n\n--- response ---\nHTTP 201\n")
	has(t, f.read(f.ev(checksDir, "AC-01", "02-get-cart.http")), `"items":[42]`)
	has(t, f.read(f.ev(checksDir, "AC-01", "03-post-cart.http")), "HTTP 400")
	has(t, f.read(f.ev(checksDir, "AC-01", "cart-before.http")), `"items":[]`)
	observed := f.read(f.ev(checksDir, "AC-01", observedFile))
	for _, line := range []string{"[AC-01] seen: the item is added", "[AC-01] seen: the cart says it holds one item", "[AC-01] seen: the cart lists item 42",
		"[AC-01] seen: an add without an item is refused", "[AC-01] seen: sh -c echo the shop is open ends with exit code 0", "[AC-01] checked with item 42"} {
		has(t, observed, line)
	}
	hasNot(t, observed, "NOT seen")
	has(t, f.read(f.ev(checksDir, "AC-01", exitCodesFile)), `"command": "sh -c echo the shop is open"`)
	f.ok("record", ticket, "AC-01", "--result", "pass", "--note", note)
	for _, c := range targets[1:] {
		f.record(c)
	}
	verdict, msg := f.finish()
	if verdict == nil {
		t.Fatal(msg)
	}
	eq(t, verdict["status"], any(Pass))
}
