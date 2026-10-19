package magiclink

import (
	"fmt"
	"html/template"
	"strings"
	"time"
)

// inviteEmail is the data behind both renderings of an org invite.
type inviteEmail struct {
	OrgName string
	Email   string
	Link    string
	Expires string
}

func (e inviteEmail) text() string {
	return fmt.Sprintf("You have been invited to join %s on RunWisp.\n\nAccept the invitation:\n%s\n\nThis invitation expires on %s. It was sent to %s; if you weren't expecting it, you can ignore this email.",
		e.OrgName, e.Link, e.Expires, e.Email)
}

func (e inviteEmail) html() (string, error) {
	var b strings.Builder
	if err := inviteHTML.Execute(&b, e); err != nil {
		return "", fmt.Errorf("magiclink: render invite: %w", err)
	}
	return b.String(), nil
}

// formatExpiry renders t in loc as "Tue 20 Oct 14:06 UTC+1": the inviter's
// wall clock with an explicit offset, so it reads right in any recipient zone.
func formatExpiry(t time.Time, loc *time.Location) string {
	t = t.In(loc)
	s := t.Format("Mon 2 Jan 15:04") + " UTC"
	_, off := t.Zone()
	if off == 0 {
		return s
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	s += fmt.Sprintf("%s%d", sign, off/3600)
	if m := off % 3600 / 60; m != 0 {
		s += fmt.Sprintf(":%02d", m)
	}
	return s
}

// inviteHTML mirrors the dashboard's light theme (theme-tokens.css: surface
// #f3f6f6, raised #ffffff, outline #e0e7e7, primary #15a0a8). Email clients
// ignore <style> and web fonts, so everything is inline on a table layout.
var inviteHTML = template.Must(template.New("invite").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<title>Join {{.OrgName}} on RunWisp</title>
</head>
<body style="margin:0;padding:0;background:#f3f6f6;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f3f6f6;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
<tr><td align="center" style="padding:40px 16px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:480px;">
<tr><td align="center" style="padding:0 0 24px;font-size:20px;font-weight:700;color:#14262a;letter-spacing:-0.01em;">
<span style="color:#15a0a8;">&#9679;</span> RunWisp
</td></tr>
<tr><td style="background:#ffffff;border:1px solid #e0e7e7;border-radius:8px;padding:32px;">
<h1 style="margin:0 0 12px;font-size:20px;line-height:28px;font-weight:600;color:#14262a;">Join {{.OrgName}} on RunWisp</h1>
<p style="margin:0 0 24px;font-size:15px;line-height:22px;color:#5a6d70;">You've been invited to join the <strong style="color:#14262a;">{{.OrgName}}</strong> organization. Accept the invitation to sign in or create your account.</p>
<table role="presentation" cellpadding="0" cellspacing="0"><tr><td style="border-radius:6px;background:#15a0a8;">
<a href="{{.Link}}" style="display:inline-block;padding:11px 22px;font-size:15px;font-weight:600;color:#ffffff;text-decoration:none;border-radius:6px;">Accept invitation &rarr;</a>
</td></tr></table>
<p style="margin:24px 0 0;font-size:13px;line-height:20px;color:#5a6d70;">This invitation expires on <strong style="color:#14262a;">{{.Expires}}</strong>.</p>
<p style="margin:16px 0 0;padding-top:16px;border-top:1px solid #e0e7e7;font-size:12px;line-height:18px;color:#869798;">Button not working? Paste this link into your browser:<br><a href="{{.Link}}" style="color:#15a0a8;word-break:break-all;">{{.Link}}</a></p>
</td></tr>
<tr><td align="center" style="padding:20px 8px 0;font-size:12px;line-height:18px;color:#869798;">
This invitation was sent to {{.Email}}. If you weren't expecting it, you can ignore this email.
</td></tr>
</table>
</td></tr>
</table>
</body>
</html>
`))
