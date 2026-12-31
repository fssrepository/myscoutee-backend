// Package testhttp adapts HTTP test handlers for clients without opening sockets.
package testhttp

import (
	"net/http"
	"net/http/httptest"
)

type Handler func(http.ResponseWriter, *http.Request)

func (h Handler) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w.Result(), nil
}
