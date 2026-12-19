package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"

	"github.com/gin-gonic/gin"
)

// pageStyle is the whole stylesheet of the OAuth pages. The pages load nothing
// from anywhere, and their Content-Security-Policy allows exactly this text.
const pageStyle = `body{font:16px/1.5 system-ui,sans-serif;margin:0;padding:24px;background:#f5f5f4;color:#1c1917}
main{max-width:420px;margin:8vh auto;padding:28px;background:#fff;border:1px solid #e7e5e4;border-radius:12px}
h1{font-size:20px;margin:0 0 16px}p{margin:0 0 12px}dl{margin:16px 0;padding:12px 16px;background:#fafaf9;border-radius:8px}
dt{font-size:13px;color:#57534e}dd{margin:0 0 10px;word-break:break-all}dd:last-child{margin:0}
form{display:flex;gap:12px;margin-top:20px}button{flex:1;padding:10px;font:inherit;border-radius:8px;border:1px solid #d6d3d1;background:#fff;cursor:pointer}
button[value=approve]{background:#1c1917;border-color:#1c1917;color:#fff}.note{font-size:13px;color:#57534e}`

// pageSecurityPolicy lets the pages run nothing and be framed by nobody: a
// consent page inside someone else's frame can be clicked through blind.
// It names no form-action: browsers apply that to the redirect following the
// form post, which leads to the client's redirect URI.
var pageSecurityPolicy = func() string {
	sum := sha256.Sum256([]byte(pageStyle))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; frame-ancestors 'none'; base-uri 'none'"
}()

// html/template escapes every value for the place it lands in, so whatever a
// client calls itself is shown as text and never becomes markup.
var pages = template.Must(template.New("oauth").Parse(`
{{define "head"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title><style>{{.Style}}</style></head><body><main>{{end}}

{{define "consent"}}{{template "head" .}}
<h1>Allow {{.ClientName}} to access your account?</h1>
<p>It will be able to call this service's tools on your behalf until you sign out everywhere.</p>
<dl>
<dt>Application</dt><dd>{{.ClientName}}</dd>
<dt>Identified by</dt><dd>{{.ClientOrigin}}</dd>
<dt>Sends you back to</dt><dd>{{.RedirectHost}}</dd>
<dt>Signed in as</dt><dd>{{.Account}}</dd>
</dl>
<p class="note">The application's name is what it says about itself. Approve only if you started this from an application you trust.</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="request_id" value="{{.RequestID}}">
<button type="submit" name="decision" value="deny">Deny</button>
<button type="submit" name="decision" value="approve">Approve</button>
</form></main></body></html>{{end}}

{{define "error"}}{{template "head" .}}
<h1>{{.Title}}</h1>
<p>{{.Message}}</p>
<p class="note">You can close this page and try again from the application.</p>
</main></body></html>{{end}}
`))

// consentPage is what the consent template shows.
type consentPage struct {
	Title        string
	Style        template.CSS
	Action       string
	RequestID    string
	ClientName   string
	ClientOrigin string
	RedirectHost string
	Account      string
}

// errorPage is what the error template shows.
type errorPage struct {
	Title   string
	Style   template.CSS
	Message string
}

// renderPage writes one of the OAuth pages. They are never cached (a consent
// page is single use) and never framed.
func renderPage(c *gin.Context, status int, name string, data any) {
	var body bytes.Buffer
	if err := pages.ExecuteTemplate(&body, name, data); err != nil {
		_ = c.Error(err)
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Header("Content-Security-Policy", pageSecurityPolicy)
	c.Header("X-Frame-Options", "DENY")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	c.Data(status, "text/html; charset=utf-8", body.Bytes())
}

// renderErrorPage tells the person at the browser that an authorization
// cannot go on. It is used whenever the browser must not, or cannot, be sent
// back to the client.
func renderErrorPage(c *gin.Context, status int, message string) {
	renderPage(c, status, "error", errorPage{
		Title:   http.StatusText(status),
		Style:   template.CSS(pageStyle),
		Message: message,
	})
}
