package oauth

// DefaultRedirectPatterns lists redirect URI glob patterns accepted by default
// for dynamic client registration and authorization. "*" matches any sequence
// of characters, including "/" and "?". All other characters are literal.
var DefaultRedirectPatterns = []string{
	"http://localhost:*",
	"http://127.0.0.1:*",
	"https://claude.ai/*",
	"https://chatgpt.com/connector/oauth/*",
	"https://chatgpt.com/connector_platform_oauth_redirect",
	"https://vscode.dev/redirect",
	"https://insiders.vscode.dev/redirect",
	"https://antigravity.google/oauth-callback",
	"https://www.cursor.com/*",
	"cursor://anysphere.cursor-mcp/oauth/*",
	"https://oauth-redirect.googleusercontent.com/r/*",
	"https://grok.com/connectors-oauth-exchange-code/",
}

// matchGlob reports whether value matches pattern, where "*" matches any
// (possibly empty) sequence of bytes, including path separators. The algorithm
// is the classic linear-time greedy wildcard matcher and has no regexp
// backtracking or escaping pitfalls.
func matchGlob(pattern, value string) bool {
	p, s := 0, 0
	star := -1
	starMatch := 0
	for s < len(value) {
		if p < len(pattern) && pattern[p] == value[s] {
			p++
			s++
		} else if p < len(pattern) && pattern[p] == '*' {
			star = p
			starMatch = s
			p++
		} else if star != -1 {
			starMatch++
			s = starMatch
			p = star + 1
		} else {
			return false
		}
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}
