package controller

import (
	"crypto/rand"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"html/template"
	"net/http"

	"github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
)

// The existing registration iframe can show this same-origin handoff. Both
// providers require a top-level browsing context for their hosted card form.
var registrationPage = template.Must(template.New("registration").Parse(`<!doctype html>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<style>body{font:1rem/1.5 system-ui;color:#24354a;background:#f5f7fb;text-align:center;padding:1.5rem}
button{font:inherit;font-weight:600;background:#13765e;color:white;border:0;border-radius:.75rem;padding:.7rem 1rem;cursor:pointer}</style>
<form method="post" target="_blank" rel="noopener noreferrer"><p>{{.Consent}}</p><button>{{.Continue}}</button></form>`))

// A new document ends the same-origin form submission before navigating
// to the validated provider URL, keeping the edge form-action policy intact.
// A provider cancel return always posts back here before closing the session.
var hostedNavigation = template.Must(template.New("navigation").Parse(`<!doctype html>
<meta charset="utf-8"><meta name="referrer" content="no-referrer">
<form method="post"></form><script nonce="{{.Nonce}}">
{{if .Target}}location.replace({{.Target}});{{else}}document.forms[0].submit();{{end}}
</script>`))

func navigateHosted(w http.ResponseWriter, target string) {
	nonce := rand.Text()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	_ = hostedNavigation.Execute(w, struct{ Nonce, Target string }{nonce, target})
}

func hostedPayment(a paymentAuth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accounts := a.Select(r)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if accounts.Demo {
			http.NotFound(w, r)
			return
		}
		confirm := r.Method == http.MethodPost
		if cancel := r.URL.Query().Get("cancel"); cancel != "" {
			if !confirm {
				navigateHosted(w, "")
				return
			}
			if code := service.CancelHostedRegistration(r.Context(), accounts.DB, cancel); code != 200 {
				w.WriteHeader(code)
				return
			}
			http.Redirect(w, r, "/game?payment=cancel", http.StatusSeeOther)
			return
		}
		action, code := service.HostedPayment(r.Context(), accounts.DB, r.URL.Query().Get("key"), confirm)
		if code != 200 {
			w.WriteHeader(code)
			return
		}
		renderHostedPayment(w, r, a, accounts.DB, action)
	}
}

func renderHostedPayment(w http.ResponseWriter, r *http.Request, a paymentAuth, db *mongo.Database, action service.HostedAction) {
	if r.Method == http.MethodPost {
		navigateHosted(w, action.Redirect)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if action.Challenge != "" {
		renderChallenge(w, action)
		return
	}
	consent := a.RequestMessage(db, r, "payment.registration.consent")
	proceed := a.RequestMessage(db, r, "payment.registration.continue")
	if consent == nil || proceed == nil {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'; form-action 'self'; base-uri 'none'")
	_ = registrationPage.Execute(w, struct{ Consent, Continue string }{*consent, *proceed})
}
