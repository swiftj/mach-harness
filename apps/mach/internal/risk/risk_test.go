package risk

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fileCase struct {
	path, tier, code string
}

func check(t *testing.T, tree string, f Facts, s Settings, cases []fileCase) {
	t.Helper()
	for _, c := range cases {
		got := Judge(c.path, f, s)
		if got.Tier != c.tier || got.Code != c.code {
			t.Errorf("%s: %s: %s (%s), wanted %s (%s): %s", tree, c.path, got.Tier, got.Code, c.tier, c.code, got.Reason)
		}
		if !strings.Contains(got.Reason, c.path) {
			t.Errorf("%s: %s: the reason does not name the file: %s", tree, c.path, got.Reason)
		}
		if Codes[got.Code] == "" {
			t.Errorf("%s: %s: code %q has no words", tree, c.path, got.Code)
		}
	}
}

// existing is a project's own folder holding these contracts.
func existing(paths ...string) func(string) bool {
	return func(p string) bool { return slices.Contains(paths, p) }
}

// A React and Vite single-page app: no server of its own, so its sign-in, session and checkout screens are ordinary
// work, and High is kept for tokens, the OAuth client, security headers and the API contract.
func TestASinglePageApp(t *testing.T) {
	f := Facts{AppType: "web", Exists: existing("src/api/openapi.yaml")}
	check(t, "vite spa", f, Settings{}, []fileCase{
		{"src/pages/Login.tsx", Medium, CodeClientScreen},
		{"src/components/LoginForm.tsx", Medium, CodeClientScreen},
		{"src/components/auth/SignInButton.tsx", Medium, CodeClientScreen},
		{"src/hooks/useSession.ts", Medium, CodeClientScreen},
		{"src/routes/settings/roles.tsx", Medium, CodeClientScreen},
		{"src/features/checkout/CheckoutPage.tsx", Medium, CodeClientScreen},
		{"src/features/subscriptions/PlanPicker.tsx", Medium, CodeClientScreen},
		{"src/api/auth.ts", Medium, CodeClientScreen},
		{"src/store/permissionsSlice.ts", Medium, CodeClientScreen},
		{"src/validation/login.schema.ts", Medium, CodeClientScreen},
		{"src/schemas/signupSchema.ts", Medium, CodeClientScreen},
		{"src/forms/profile.schema.ts", Low, CodeOrdinary},
		{"src/features/pricing/PricingTable.tsx", Low, CodeOrdinary},
		{"src/App.tsx", Low, CodeOrdinary},
		{"src/main.ts", Low, CodeOrdinary},
		{"src/types/api.d.ts", Low, CodeOrdinary},
		{"src/auth/tokenStorage.ts", High, CodeClientToken},
		{"src/lib/authStore.ts", High, CodeClientToken},
		{"src/api/interceptors/authInterceptor.ts", High, CodeClientToken},
		{"src/lib/jwt.ts", High, CodeClientToken},
		{"src/auth/oauthConfig.ts", High, CodeOAuthClient},
		{"src/authConfig.ts", High, CodeOAuthClient},
		{"src/msal.ts", High, CodeOAuthClient},
		{"src/lib/OAuthClient.ts", High, CodeOAuthClient},
		{"public/_headers", High, CodeSecurityHeaders},
		{"src/security/csp.ts", High, CodeSecurityHeaders},
		{"src/api/openapi.yaml", High, CodeContract},
		{"src/api/openapi-next.yaml", Low, CodeOrdinary}, // a new contract: nothing depends on it yet
		{"supabase/migrations/0001_init.sql", High, CodeDatabaseSchema},
	})
}

// A Next.js app with server routes: its route handlers, middleware and server-only modules are server code.
func TestANextAppWithServerRoutes(t *testing.T) {
	f := Facts{AppType: "web", HasServer: true, Exists: existing()}
	check(t, "next", f, Settings{}, []fileCase{
		{"app/api/auth/[...nextauth]/route.ts", High, CodeServerAuth},
		{"pages/api/checkout.ts", High, CodeMoney},
		{"src/app/api/webhooks/stripe/route.ts", High, CodeMoney},
		{"lib/stripe.server.ts", High, CodeMoney},
		{"lib/auth.ts", High, CodeServerAuth},
		{"prisma/schema.prisma", High, CodeDatabaseSchema},
		{"src/db/schema.ts", High, CodeDatabaseSchema},
		{"app/login/page.tsx", Medium, CodeClientScreen},
		{"app/(shop)/checkout/page.tsx", Medium, CodeClientScreen},
		{"components/CheckoutButton.tsx", Medium, CodeClientScreen},
		{"lib/validations/auth.ts", Medium, CodeClientScreen},
		{"app/pricing/page.tsx", Low, CodeOrdinary},
		{"app/layout.tsx", Low, CodeOrdinary},
		{"next.config.js", Low, CodeOrdinary},
		{"src/lib/schema.ts", Low, CodeOrdinary},
	})
}

// A Rails app: controllers, models and policies are server code; views and app/javascript are what the person sees.
func TestARailsApp(t *testing.T) {
	f := Facts{AppType: "web", HasServer: true, Exists: existing()}
	check(t, "rails", f, Settings{}, []fileCase{
		{"app/controllers/sessions_controller.rb", High, CodeServerAuth},
		{"app/controllers/concerns/authentication.rb", High, CodeServerAuth},
		{"app/policies/invoice_policy.rb", High, CodeServerAuth},
		{"app/models/ability.rb", High, CodeServerAuth},
		{"app/models/subscription.rb", High, CodeMoney},
		{"app/services/user_deletion_service.rb", High, CodeDataDeletion},
		{"app/jobs/purge_inactive_accounts_job.rb", High, CodeDataDeletion},
		{"db/migrate/20240101120000_add_roles.rb", High, CodeDatabaseSchema},
		{"db/schema.rb", High, CodeDatabaseSchema},
		{"db/structure.sql", High, CodeDatabaseSchema},
		{"app/views/sessions/new.html.erb", Medium, CodeClientScreen},
		{"app/javascript/controllers/login_controller.js", Medium, CodeClientScreen},
		{"app/assets/stylesheets/checkout.css", Medium, CodeClientScreen},
		{"app/controllers/pricing_controller.rb", Low, CodeOrdinary},
		{"app/models/article.rb", Low, CodeOrdinary},
		{"config/routes.rb", Low, CodeOrdinary},
	})
}

// A Go service: every Go file is server code.
func TestAGoService(t *testing.T) {
	f := Facts{AppType: "api", HasServer: true, Exists: existing("api/orders.proto")}
	check(t, "go service", f, Settings{}, []fileCase{
		{"internal/auth/middleware.go", High, CodeServerAuth},
		{"internal/session/store.go", High, CodeServerAuth},
		{"internal/rbac/check.go", High, CodeServerAuth},
		{"internal/billing/charge.go", High, CodeMoney},
		{"internal/ledger/post.go", High, CodeMoney},
		{"internal/store/purge.go", High, CodeDataDeletion},
		{"internal/middleware/security_headers.go", High, CodeSecurityHeaders},
		{"api/orders.proto", High, CodeContract},
		{"api/new.proto", Low, CodeOrdinary},
		{"migrations/0003_add_index.sql", High, CodeDatabaseSchema},
		{"ent/schema/user.go", High, CodeDatabaseSchema},
		{"internal/handlers/health.go", Low, CodeOrdinary},
		{"internal/pricing/quote.go", Low, CodeOrdinary},
		{"cmd/server/main.go", Low, CodeOrdinary},
		{"web/static/login.html", Medium, CodeClientScreen},
		{"README.md", Low, CodeOrdinary},
	})
}

// A monorepo with apps/web and apps/api: the folder says which side a file is on.
func TestAMonorepo(t *testing.T) {
	f := Facts{AppType: "web", HasServer: true, PublishedTypes: map[string]bool{"packages/sdk/dist/index.d.ts": true},
		Exists: existing("packages/sdk/dist/index.d.ts", "packages/sdk/src/internal.d.ts", "apps/api/schema.graphql")}
	check(t, "monorepo", f, Settings{}, []fileCase{
		{"apps/web/src/hooks/useAuth.ts", Medium, CodeClientScreen},
		{"apps/web/src/pages/Billing.tsx", Medium, CodeClientScreen},
		{"apps/web/src/api/payments.ts", Medium, CodeClientScreen},
		{"apps/web/src/lib/tokenStore.ts", High, CodeClientToken},
		{"apps/web/vite.config.ts", Low, CodeOrdinary},
		{"packages/ui/src/LoginButton.tsx", Medium, CodeClientScreen},
		{"apps/api/src/auth/guard.ts", High, CodeServerAuth},
		{"apps/api/src/orders/orders.guard.ts", High, CodeServerAuth},
		{"apps/api/src/payments/refund.ts", High, CodeMoney},
		{"apps/api/src/users/delete-user.ts", High, CodeDataDeletion},
		{"apps/api/src/users/users.service.ts", Low, CodeOrdinary},
		{"apps/api/schema.graphql", High, CodeContract},
		{"packages/sdk/dist/index.d.ts", High, CodeContract},
		{"packages/sdk/src/internal.d.ts", Low, CodeOrdinary},
	})
}

// A project names its own enforcement points, and places that never count; the first wins where both name a file.
func TestAProjectTunesTheRule(t *testing.T) {
	f := Facts{AppType: "web", HasServer: true, Exists: existing()}
	s := Settings{Always: []string{"src/policies/", "*.gate.ts", "apps/api/src/access/**/*.ts"},
		Never: []string{"src/features/billing/", "src/policies/legacy/", "fixtures"}}
	check(t, "tuned", f, s, []fileCase{
		{"src/policies/can_edit.ts", High, CodeProjectPoint},
		{"src/policies/legacy/old.ts", High, CodeProjectPoint},
		{"lib/orders.gate.ts", High, CodeProjectPoint},
		{"apps/api/src/access/rules/team.ts", High, CodeProjectPoint},
		{"src/features/billing/charges.ts", Low, CodeProjectIgnored},
		{"test/fixtures/auth/session.ts", Low, CodeProjectIgnored},
		{"src/billing/charges.ts", High, CodeMoney},
	})
}

func TestWordsSplitAtHumpsAndSeparators(t *testing.T) {
	for in, want := range map[string]string{
		"src/hooks/useSignIn.ts":       "src hooks use sign in ts",
		"XMLHttpRequest.js":            "xml http request js",
		"app/api/[...nextauth]/route":  "app api nextauth route",
		"db/migrate/2024_add_roles.rb": "db migrate 2024 add roles rb",
		"src/OAuth2Client.ts":          "src oauth2 client ts",
	} {
		if got := strings.Join(Words(in), " "); got != want {
			t.Errorf("%s: %q, wanted %q", in, got, want)
		}
	}
}

func TestTiersCompare(t *testing.T) {
	if !Higher(High, Medium) || !Higher(Medium, Low) || Higher(Low, High) || Higher("", Low) || Higher(High, "") {
		t.Error("tiers out of order")
	}
}

// ReadFacts tells a single-page app from a project with a server, and finds the declaration files a package publishes.
func TestReadFactsFromAProjectOnDisk(t *testing.T) {
	write := func(root, name, text string) {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	spa := t.TempDir()
	write(spa, "package.json", `{"name": "shop", "dependencies": {"react": "19", "vite": "6"}}`)
	write(spa, "src/App.tsx", "")
	if f := ReadFacts(spa, "web"); f.HasServer {
		t.Error("a Vite app has no server of its own")
	}
	next := t.TempDir()
	write(next, "package.json", `{"dependencies": {"next": "15"}}`)
	if f := ReadFacts(next, "web"); !f.HasServer {
		t.Error("a Next.js app has server code")
	}
	mono := t.TempDir()
	write(mono, "package.json", `{"private": true}`)
	write(mono, "apps/api/package.json", `{}`)
	write(mono, "packages/sdk/package.json", `{"types": "./dist/index.d.ts", "exports": {".": {"types": "./dist/index.d.ts", "import": "./dist/index.js"}, "./react": {"types": "./dist/react.d.mts"}}}`)
	write(mono, "node_modules/left-pad/package.json", `{"types": "index.d.ts"}`)
	f := ReadFacts(mono, "web")
	if !f.HasServer {
		t.Error("apps/api is a server")
	}
	for _, want := range []string{"packages/sdk/dist/index.d.ts", "packages/sdk/dist/react.d.mts"} {
		if !f.PublishedTypes[want] {
			t.Errorf("%s is published: %v", want, f.PublishedTypes)
		}
	}
	if f.PublishedTypes["node_modules/left-pad/index.d.ts"] {
		t.Error("dependencies are not the project's own packages")
	}
	if !Contract("packages/sdk/dist/react.d.mts", f.PublishedTypes) || Contract("packages/sdk/src/other.d.ts", f.PublishedTypes) {
		t.Error("only a published declaration file is a contract")
	}
}

func TestPatterns(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"src/auth/", "src/auth/guard.ts", true},
		{"src/auth/", "lib/src/auth/guard.ts", false},
		{"auth/", "lib/src/auth/guard.ts", true},
		{"auth/", "lib/auth", false},
		{"*.policy.ts", "a/b/orders.policy.ts", true},
		{"app/guards/*.ts", "app/guards/x.ts", true},
		{"app/guards/*.ts", "app/guards/deep/x.ts", false},
		{"app/**/*.rb", "app/models/deep/x.rb", true},
		{"app/**/*.rb", "app/x.rb", true},
		{"./config/security.ts", "config/security.ts", true},
		{"", "anything", false},
	} {
		if got := Match(c.pattern, c.path); got != c.want {
			t.Errorf("%q on %q: %v, wanted %v", c.pattern, c.path, got, c.want)
		}
	}
}
