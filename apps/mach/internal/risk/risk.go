// Package risk is the one place MACH decides how risky a change to a file is: High, Medium or Low, with a stable code
// and a reason a person can read. The ticket station's security-scan intake, the intent station's small-change and plan
// rules, and Product Studio's routing all call it, so there is one definition.
//
// Risk follows where a rule is enforced, not what a file is called. High is kept for the place a rule is enforced or
// something that cannot be undone: server-side sign-in and permission checks, code that moves money, a database schema
// or migration, an existing published contract, deleting stored data. A screen that shows or collects those things is
// Medium. In client-only code (a single-page app, or a client folder of a project that also has a server) High is kept
// for a short list: where tokens are stored and handled, the OAuth client settings, security headers and the
// content-security policy, and the API contract.
//
// Judge is pure: a path, the project's facts and its settings in; a Judgement out. Project (facts.go) reads the facts of
// a project on disk once and judges its files.
package risk

import (
	"path"
	"regexp"
	"strings"
	"unicode"
)

// The tiers, highest first.
const (
	High   = "High"
	Medium = "Medium"
	Low    = "Low"
)

// Tiers is every tier, highest first.
var Tiers = []string{High, Medium, Low}

// Rank is a tier's place in Tiers: 0 for High, 2 for Low, -1 for anything else.
func Rank(tier string) int {
	for i, t := range Tiers {
		if t == tier {
			return i
		}
	}
	return -1
}

// Higher reports whether tier a is above tier b. A tier MACH does not know is above none and below none.
func Higher(a, b string) bool {
	ra, rb := Rank(a), Rank(b)
	return ra >= 0 && rb >= 0 && ra < rb
}

// The codes a file's judgement carries. They are stable: records and tests go by them, never by the reason's words.
const (
	// High, anywhere.
	CodeDatabaseSchema = "database-schema"    // a database schema or migration
	CodeContract       = "published-contract" // an existing contract others build against
	CodeProjectPoint   = "project-enforcement-point"
	// High, in server code or code that is not plainly client code.
	CodeServerAuth   = "server-auth"   // a sign-in, session or permission check
	CodeMoney        = "money"         // code that moves money
	CodeDataDeletion = "data-deletion" // code that deletes stored data
	// High, in client-only code (and in server code, for security headers).
	CodeClientToken     = "client-token"     // where tokens are stored and handled
	CodeOAuthClient     = "oauth-client"     // the OAuth or OpenID client settings
	CodeSecurityHeaders = "security-headers" // security headers and the content-security policy
	// Medium.
	CodeClientScreen = "client-screen" // a screen, component, hook or client-side check about one of the above
	// Low.
	CodeProjectIgnored = "project-ignored"
	CodeOrdinary       = "ordinary"
)

// The codes a ticket's tier carries when no single file decided it (work records them in cell.json's risk_reason).
const (
	CodeGroomed     = "groomed"        // grooming judged it High, for the reason in intent.md
	CodePlanned     = "planned"        // the plan raised it, for the reason in plan.md
	CodeScanFloor   = "scan-floor"     // a security scan's label holds the tier up
	CodePersonLower = "person-lowered" // a person lowered it, with their reason
)

// Codes is what each code means, in words for a person.
var Codes = map[string]string{
	CodeDatabaseSchema:  "a database schema or migration",
	CodeContract:        "an existing contract that others build against",
	CodeProjectPoint:    "a place this project names as where its rules are enforced (risk.enforcement_points)",
	CodeServerAuth:      "server-side sign-in, session or permission checks",
	CodeMoney:           "code that moves money",
	CodeDataDeletion:    "code that deletes stored data",
	CodeClientToken:     "where the client stores and handles tokens",
	CodeOAuthClient:     "the OAuth or OpenID client settings",
	CodeSecurityHeaders: "security headers or the content-security policy",
	CodeClientScreen:    "a screen or client code that shows or collects something sensitive; the rule is enforced elsewhere",
	CodeProjectIgnored:  "a place this project says never counts (risk.not_enforcement_points)",
	CodeOrdinary:        "ordinary product code",
	CodeGroomed:         "grooming judged the change High",
	CodePlanned:         "the plan raised the tier",
	CodeScanFloor:       "a security scan's label holds the tier up",
	CodePersonLower:     "a person lowered the tier",
}

// Judgement is the tier of a change to one file, its code, and why.
type Judgement struct {
	Tier   string `json:"tier"`
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

// Sides of the code a file holds.
const (
	Client  = "client"
	Server  = "server"
	Unknown = ""
)

// Facts are what Judge knows of the project besides the path.
type Facts struct {
	// AppType is the app type the plan or the settings name (web, cli, api, grpc, rest, desktop, mobile, library), or "".
	AppType string
	// HasServer: the project holds server code of its own (a server folder, a backend language, a server framework).
	// A web project without it is a single-page app, and all of its code is client code.
	HasServer bool
	// PublishedTypes are the TypeScript declaration files a package publishes as its types (types, typings or exports
	// in its package.json), as paths from the project's root.
	PublishedTypes map[string]bool
	// Exists reports whether a contract file is already in the project's own folder; nil counts every one as there.
	Exists func(path string) bool
	// MigrationDirs are the folders database migrations live in; nil is MigrationDirs.
	MigrationDirs []string
}

// Settings are a project's own risk settings (config's risk section).
type Settings struct {
	// Always are folders or patterns that are this project's enforcement points: a change there is always High.
	Always []string
	// Never are folders or patterns that never make a change High (unless Always names them too).
	Never []string
}

// MigrationDirs are the folders a database migration lives in (0.38.1 baseline.py MIGRATION_DIRS, with drizzle's).
var MigrationDirs = []string{"migrations/", "alembic/", "db/migrate/", "prisma/", "db/migrations/", "flyway/", "liquibase/",
	"supabase/migrations/", "drizzle/"}

// Judge is the tier of a change to the file at p (a path from the project's root), its code and why.
func Judge(p string, f Facts, s Settings) Judgement {
	p = Clean(p)
	if p == "" {
		return Judgement{Tier: Low, Code: CodeOrdinary, Reason: "No file was named."}
	}
	say := func(tier, code, why string) Judgement {
		return Judgement{Tier: tier, Code: code, Reason: p + " " + why}
	}
	if MatchAny(s.Always, p) {
		return say(High, CodeProjectPoint, "is one of this project's enforcement points (risk.enforcement_points in .factory/config.json), so a change there is High risk.")
	}
	if MatchAny(s.Never, p) {
		return say(Low, CodeProjectIgnored, "is a place this project says never makes a change High (risk.not_enforcement_points in .factory/config.json).")
	}
	if DatabaseSchema(p, f.MigrationDirs) {
		return say(High, CodeDatabaseSchema, "is a database schema or migration; a schema change cannot simply be undone, so it is High risk.")
	}
	if Contract(p, f.PublishedTypes) && (f.Exists == nil || f.Exists(p)) {
		return say(High, CodeContract, "is a contract that already exists in the project's own folder; others build against it, so changing it is High risk.")
	}
	words := Words(p)
	side := SideOf(p, f)
	if headers(p, words) {
		return say(High, CodeSecurityHeaders, "sets security headers or the content-security policy, which is High risk.")
	}
	if side == Client {
		switch {
		case tokens(words):
			return say(High, CodeClientToken, "is where the client stores or handles tokens, which is High risk.")
		case oauthClient(words):
			return say(High, CodeOAuthClient, "holds the OAuth or OpenID client settings, which is High risk.")
		case auth(words) || money(words) || deletion(words):
			return say(Medium, CodeClientScreen, "is client code: a screen, component or check about sign-in, money or data that the server enforces. It is ordinary work, reviewed at Medium.")
		}
		return say(Low, CodeOrdinary, "is ordinary client code.")
	}
	where := "server code"
	if side == Unknown {
		where = "code outside any client folder"
	}
	switch {
	case auth(words) || (side == Server && has(words, guardRE)):
		return say(High, CodeServerAuth, "is "+where+" for sign-in, sessions or permissions: where that rule is enforced, so it is High risk.")
	case money(words):
		return say(High, CodeMoney, "is "+where+" that moves money, which is High risk.")
	case deletion(words):
		return say(High, CodeDataDeletion, "is "+where+" that deletes stored data, which cannot be undone, so it is High risk.")
	}
	return say(Low, CodeOrdinary, "is ordinary code.")
}

// Clean is a path as Judge reads it: forward slashes, no leading "./" or "/".
func Clean(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	return strings.TrimLeft(p, "/")
}

// contractRE is what makes a file a contract by its form: Protocol Buffers, OpenAPI or Swagger, JSON Schema, GraphQL,
// Avro or Thrift. A TypeScript declaration file counts only when its package publishes it (Contract).
var contractRE = regexp.MustCompile(`(?i)(\.proto$|(^|/)(openapi|swagger)[^/]*\.(ya?ml|json)$|\.schema\.json$|\.graphql$|\.avsc$|\.thrift$)`)

// Contract reports whether a file is a contract others build against: a .proto, OpenAPI or Swagger document, JSON
// Schema, GraphQL schema, Avro or Thrift file, or a .d.ts its package publishes as its types.
func Contract(p string, published map[string]bool) bool {
	p = Clean(p)
	if contractRE.MatchString(p) {
		return true
	}
	return declaration(p) && published[p]
}

// DatabaseSchema reports whether a file is a database schema or migration: in a migration folder, SQL, a Prisma
// schema, Rails' schema.rb, or a file named schema in a database folder (drizzle's db/schema.ts). A validation schema
// (login.schema.ts, a zod, yup or joi file, a form schema) is not one.
func DatabaseSchema(p string, migrationDirs []string) bool {
	if migrationDirs == nil {
		migrationDirs = MigrationDirs
	}
	lower := strings.ToLower(Clean(p))
	for _, prefix := range migrationDirs {
		if strings.HasPrefix(lower, prefix) || strings.Contains(lower, "/"+prefix) {
			return true
		}
	}
	base := path.Base(lower)
	switch {
	case strings.HasSuffix(base, ".sql"), strings.HasSuffix(base, ".prisma"), base == "schema.rb":
		return true
	case strings.Contains(lower, "/ent/schema/") || strings.HasPrefix(lower, "ent/schema/"):
		return true // ent's schema is Go code that defines the tables
	}
	stem, _, _ := strings.Cut(base, ".")
	if stem == "schema" && strings.Count(base, ".") == 1 {
		dir := path.Base(path.Dir(lower))
		return dir == "db" || dir == "database" || dir == "drizzle" || dir == "prisma"
	}
	return false
}

// Words is a path split into lower-case words at slashes, dots, hyphens, underscores and camelCase humps:
// "src/hooks/useSignIn.ts" is src, hooks, use, sign, in, ts.
func Words(p string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, strings.ToLower(b.String()))
			b.Reset()
		}
	}
	runes := []rune(strings.ReplaceAll(p, "OAuth", "Oauth")) // one word, not "o" and "auth"
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		b.WriteRune(r)
	}
	flush()
	return out
}

func has(words []string, re *regexp.Regexp) bool {
	for _, w := range words {
		if re.MatchString(w) {
			return true
		}
	}
	return false
}

// pair reports two words next to each other ("sign", "in").
func pair(words []string, first, second *regexp.Regexp) bool {
	for i := 0; i+1 < len(words); i++ {
		if first.MatchString(words[i]) && second.MatchString(words[i+1]) {
			return true
		}
	}
	return false
}

// both reports a word of each kind anywhere in the path.
func both(words []string, a, b *regexp.Regexp) bool { return has(words, a) && has(words, b) }

func re(s string) *regexp.Regexp { return regexp.MustCompile(`\A(?:` + s + `)\z`) }

var (
	authRE    = re(`auth|authn|authz|authenticat\w*|authori[sz]\w*|login|logout|signin|signup|sessions?|passwords?|oauth\d?|oidc|openid|sso|saml|jwt|permissions?|rbac|acls?|roles?|credentials?`)
	signRE    = re(`sign|log`)
	inUpRE    = re(`in|up|out`)
	accessRE  = re(`access`)
	controlRE = re(`control`)
	// Money: what moves it. Pricing is not on the list: showing or computing a price moves nothing.
	moneyRE = re(`billing|payments?|invoices?|invoicing|checkout|subscriptions?|stripe|charges?|refunds?|wallets?|ledgers?|payouts?|paypal|braintree|adyen`)
	// In server code these are permission checks by another name (Pundit's policies, CanCan's abilities, Nest's guards).
	guardRE    = re(`polic(?:y|ies)|guards?|abilit(?:y|ies)|authorizers?`)
	purgeRE    = re(`purge|erasure|retention`)
	deleteRE   = re(`delete|deletion|destroy|erase`)
	storedRE   = re(`accounts?|users?|data|records?|tenants?|customers?`)
	tokenRE    = re(`tokens?|jwt|keychain|keystore|securestore|csrf`)
	holderRE   = re(`auth|session|credentials?`)
	keepRE     = re(`storage|store|persist|persistence|cookies?|interceptors?`)
	oauthRE    = re(`oauth\d?|oidc|openid|pkce|msal|auth0|okta|cognito`)
	settingsRE = re(`config|configuration|settings`)
	ssoRE      = re(`auth|sso`)
	cspRE      = re(`csp|helmet`)
	securityRE = re(`security`)
	headersRE  = re(`headers`)
	contentRE  = re(`content`)
	policyRE   = re(`policy`)
)

func auth(w []string) bool {
	return has(w, authRE) || pair(w, signRE, inUpRE) || pair(w, accessRE, controlRE)
}

func money(w []string) bool { return has(w, moneyRE) }

func deletion(w []string) bool { return has(w, purgeRE) || both(w, deleteRE, storedRE) }

func tokens(w []string) bool { return has(w, tokenRE) || both(w, holderRE, keepRE) }

func oauthClient(w []string) bool { return has(w, oauthRE) || both(w, ssoRE, settingsRE) }

func headers(p string, w []string) bool {
	return path.Base(p) == "_headers" || has(w, cspRE) || pair(w, securityRE, headersRE) ||
		(both(w, contentRE, securityRE) && has(w, policyRE))
}

// Server languages: a file in one of them is server code wherever it sits.
var serverExt = map[string]bool{".go": true, ".rb": true, ".py": true, ".java": true, ".kt": true, ".scala": true, ".cs": true,
	".php": true, ".rs": true, ".ex": true, ".exs": true, ".erl": true, ".sql": true, ".prisma": true}

// Client files: screens, styles and templates.
var clientExt = map[string]bool{".tsx": true, ".jsx": true, ".vue": true, ".svelte": true, ".css": true, ".scss": true, ".sass": true,
	".less": true, ".html": true, ".erb": true, ".haml": true, ".slim": true, ".astro": true}

// Folders that hold a client app, as the first folder or under apps/ or packages/ (apps/web), or Rails' own.
var clientRoots = map[string]bool{"client": true, "frontend": true, "web": true, "webapp": true, "web-app": true, "ui": true, "spa": true,
	"www": true, "mobile": true, "ios": true, "android": true}

var scriptExt = map[string]bool{".ts": true, ".js": true, ".mts": true, ".mjs": true, ".cts": true, ".cjs": true}

var validationRE = re(`schemas?|validations?|validators?|validate|zod|yup|joi|valibot`)

// Folders inside an app that hold client code.
var clientDirs = map[string]bool{"components": true, "pages": true, "screens": true, "views": true, "hooks": true, "composables": true,
	"layouts": true, "styles": true, "public": true, "assets": true, "ui": true, "widgets": true, "forms": true}

// Folders that hold server code.
var serverDirs = map[string]bool{"server": true, "servers": true, "backend": true, "api": true, "functions": true, "lambda": true,
	"lambdas": true, "controllers": true, "middleware": true, "middlewares": true, "resolvers": true, "policies": true, "guards": true}

var (
	frameworkServerRE = regexp.MustCompile(`(?i)(^|/)(pages|app)/api/|(^|/)app/(.+/)?route\.[mc]?[jt]sx?$|(^|/)(src/)?middleware\.[mc]?[jt]s$|` +
		`\.server\.[mc]?[jt]sx?$|(^|/)\+server\.[jt]s$|(^|/)server\.[mc]?[jt]s$|(^|/)hooks\.server\.[jt]s$`)
	railsClientRE = regexp.MustCompile(`(?i)(^|/)app/(javascript|frontend|assets|views)/`)
)

// SideOf is whether a file is client code, server code, or cannot be told (Unknown). Server languages and the server
// files of web frameworks (Next.js API routes and route handlers, middleware, *.server.ts) are server code; a client
// app's folder (client/, frontend/, apps/web/, Rails' app/javascript and app/views) and screen files (.tsx, .vue, CSS)
// are client code; in a single-page app (app type web with no server of its own) and a mobile app, every file is.
func SideOf(p string, f Facts) string {
	p = Clean(p)
	lower := strings.ToLower(p)
	if serverExt[path.Ext(lower)] {
		return Server
	}
	if frameworkServerRE.MatchString(lower) {
		return Server
	}
	segments := strings.Split(lower, "/")
	dirs := segments[:len(segments)-1]
	if railsClientRE.MatchString(lower) {
		return Client
	}
	for i, d := range dirs {
		if clientRoots[d] && (i == 0 || dirs[i-1] == "apps" || dirs[i-1] == "packages") {
			return Client
		}
	}
	spa := f.AppType == "web" && !f.HasServer
	if !spa {
		for _, d := range dirs {
			if serverDirs[d] {
				return Server
			}
		}
	}
	for _, d := range dirs {
		if clientDirs[d] {
			return Client
		}
	}
	if clientExt[path.Ext(lower)] {
		return Client
	}
	// A JavaScript or TypeScript validation schema (login.schema.ts, a zod, yup or joi file) checks a form's input; it
	// is not where a rule is enforced, even when a server runs it too.
	if scriptExt[path.Ext(lower)] && has(Words(p), validationRE) {
		return Client
	}
	if spa || f.AppType == "mobile" {
		return Client
	}
	return Unknown
}

// MatchAny reports whether any pattern names the path. A pattern is gitignore-like: "src/auth/" is a folder and
// everything under it; a pattern with a slash is matched from the project's root ("app/policies/*.rb"); one without a
// slash is matched against each folder and the file's name ("guards", "*.policy.ts"). "*" and "?" stay within one
// folder, "**" crosses folders.
func MatchAny(patterns []string, p string) bool {
	p = Clean(p)
	for _, pattern := range patterns {
		if Match(pattern, p) {
			return true
		}
	}
	return false
}

// Match reports whether one pattern names the path (see MatchAny).
func Match(pattern, p string) bool {
	pattern = Clean(pattern)
	if pattern == "" {
		return false
	}
	folder := strings.HasSuffix(pattern, "/")
	pattern = strings.TrimSuffix(pattern, "/")
	if !strings.Contains(pattern, "/") {
		parts := strings.Split(p, "/")
		if folder {
			parts = parts[:len(parts)-1]
		}
		for _, part := range parts {
			if glob(pattern).MatchString(part) {
				return true
			}
		}
		return false
	}
	if folder {
		return glob(pattern + "/**").MatchString(p)
	}
	return glob(pattern).MatchString(p) || glob(pattern+"/**").MatchString(p)
}

func glob(pattern string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`\A`)
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '*' && i+1 < len(pattern) && pattern[i+1] == '*':
			i++
			if i+1 < len(pattern) && pattern[i+1] == '/' {
				i++
				b.WriteString(`(?:.*/)?`)
			} else {
				b.WriteString(`.*`)
			}
		case c == '*':
			b.WriteString(`[^/]*`)
		case c == '?':
			b.WriteString(`[^/]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`\z`)
	return regexp.MustCompile(`(?i)` + b.String())
}
