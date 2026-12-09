package spec

import (
	"errors"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Error pages replace nginx's own error responses (missing file, upstream down, upload too
// large, WAF block). Responses from the website's code are never replaced.

const (
	ErrorPagesPanel  = "panel"
	ErrorPagesCustom = "custom"
	ErrorPagesOff    = "off"

	// ErrorPageRoot holds default/ and sites/<domain>/, readable by nginx.
	ErrorPageRoot = "/var/lib/kite-agent/errors"
	// ErrorPageURI is the internal location the pages are served from.
	ErrorPageURI = "/_kp_errors/"
	MaxErrorPage = 32 << 10
)

// ErrorCodes are the statuses that get a page, with a neutral title and message.
var ErrorCodes = []int{400, 401, 403, 404, 405, 408, 413, 414, 429, 500, 502, 503, 504}

var errorText = map[int][2]string{
	400: {"Bad request", "The request could not be understood by the server."},
	401: {"Unauthorized", "You need to sign in to view this page."},
	403: {"Forbidden", "You do not have permission to view this page."},
	404: {"Page not found", "The page you are looking for does not exist or has been moved."},
	405: {"Method not allowed", "This kind of request is not allowed here."},
	408: {"Request timeout", "The request took too long. Please try again."},
	413: {"Content too large", "The file or data you sent is larger than this website accepts."},
	414: {"Address too long", "The web address is longer than the server can handle."},
	429: {"Too many requests", "You sent too many requests in a short time. Please wait a moment and try again."},
	500: {"Internal server error", "Something went wrong on the server. Please try again later."},
	502: {"Bad gateway", "The website is not responding right now. Please try again in a moment."},
	503: {"Service unavailable", "The website is temporarily unavailable. Please try again later."},
	504: {"Gateway timeout", "The website took too long to respond. Please try again in a moment."},
}

func validErrorPages(mode string, pages map[string]string) error {
	if !slices.Contains([]string{ErrorPagesPanel, ErrorPagesCustom, ErrorPagesOff}, mode) {
		return errors.New("invalid error page mode")
	}
	for code, body := range pages {
		n, err := strconv.Atoi(code)
		if err != nil || !slices.Contains(ErrorCodes, n) || strconv.Itoa(n) != code {
			return errors.New("invalid error page status code")
		}
		if len(body) > MaxErrorPage {
			return errors.New("an error page may be at most 32 KB")
		}
		if !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
			return errors.New("error pages must be UTF-8 text")
		}
	}
	return nil
}

// DefaultErrorPage is the neutral page for a status: no branding, no server name or version,
// no external resources, light and dark.
func DefaultErrorPage(code int) string {
	t := errorText[code]
	if t[0] == "" {
		t = [2]string{"Error", "The request could not be completed."}
	}
	c, title, msg := strconv.Itoa(code), html.EscapeString(t[0]), html.EscapeString(t[1])
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex">
<title>` + c + ` ` + title + `</title>
<style>
:root{color-scheme:light dark;--bg:#f7f7f8;--fg:#1c1c1f;--muted:#6b6b73;--line:#e4e4e7}
@media (prefers-color-scheme:dark){:root{--bg:#111113;--fg:#ececef;--muted:#9d9da6;--line:#2a2a2e}}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:460px;text-align:center}
.code{font-size:72px;font-weight:700;letter-spacing:-2px;line-height:1;margin:0}
h1{font-size:20px;margin:16px 0 8px}
p{color:var(--muted);margin:0 0 24px}
a{display:inline-block;padding:8px 16px;border:1px solid var(--line);border-radius:8px;color:inherit;text-decoration:none}
a:hover{border-color:var(--muted)}
</style>
</head>
<body>
<main>
<p class="code">` + c + `</p>
<h1>` + title + `</h1>
<p>` + msg + `</p>
<a href="/">Go to the home page</a>
</main>
</body>
</html>
`
}

// Document root

const (
	DefaultDocRoot = "public"
	MaxNginxConf   = 64 << 10
)

var docRootSeg = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)

// ValidDocRoot accepts "." (the website folder itself) or a folder inside it. logs/ and
// tmp/ (PHP sessions, uploads) are never served, and hidden or ".." segments are refused.
func ValidDocRoot(p string) error {
	if p == "." {
		return nil
	}
	segs := strings.Split(p, "/")
	if p == "" || len(segs) > 6 {
		return errors.New("invalid document root")
	}
	for _, seg := range segs {
		if !docRootSeg.MatchString(seg) {
			return errors.New("document root: use folder names with letters, digits, . _ - (no .. or hidden folders)")
		}
	}
	if segs[0] == "logs" || segs[0] == "tmp" {
		return errors.New("document root cannot be the logs or tmp folder")
	}
	return nil
}
