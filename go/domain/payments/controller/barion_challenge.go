package controller

import (
	"html/template"
	"net/http"

	"github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
)

// Isolate the issuer SDK from the application's origin and credentials.
// It can request completion only through this short-lived action URL.
// The backend re-reads the payment state before accepting any payment.
var barionChallengePage = template.Must(template.New("barion").Parse(`<!doctype html>
<meta charset="utf-8"><meta name="referrer" content="no-referrer">
<link rel="stylesheet" href="{{.Origin}}/static/barion.offsitegw.min.css">
<script src="{{.Origin}}/static/barion.offsitegw.min.js"></script>
<body><script>
const gateway = new Barion.OffsiteGw({
 onAuthenticationSucceeded() { fetch(location.href,{method:"POST",mode:"no-cors",credentials:"omit",referrerPolicy:"no-referrer"}); },
 onAuthenticationFailed() { }
});
document.addEventListener("DOMContentLoaded", function () {
 gateway.init();
 gateway.authenticate({{.Challenge}});
});
</script></body>`))

func renderChallenge(w http.ResponseWriter, action service.HostedAction) {
	if action.Provider != "barion" || action.Origin == "" {
		w.WriteHeader(409)
		return
	}
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms; default-src 'none'; frame-ancestors 'self'; script-src 'unsafe-inline' "+action.Origin+"; style-src 'unsafe-inline' "+action.Origin+"; frame-src https:; connect-src 'self' "+action.Origin+"; img-src https: data:; base-uri 'none'")
	_ = barionChallengePage.Execute(w, action)
}
