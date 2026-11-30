package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/vavallee/bindery/internal/auth"
)

// kindleRouteHandler is the surface registerKindleRoutes needs (kindle fork).
type kindleRouteHandler interface {
	GetMailConfig(http.ResponseWriter, *http.Request)
	SetMailConfig(http.ResponseWriter, *http.Request)
	TestMail(http.ResponseWriter, *http.Request)
	ListDeliveries(http.ResponseWriter, *http.Request)
	SetUserKindle(http.ResponseWriter, *http.Request)
	GetMyKindle(http.ResponseWriter, *http.Request)
	SetMyKindle(http.ResponseWriter, *http.Request)
	SendLibraryBook(http.ResponseWriter, *http.Request)
}

// inviteAdminRouteHandler is the admin half of the invite routes.
type inviteAdminRouteHandler interface {
	ListInvites(http.ResponseWriter, *http.Request)
	CreateInvite(http.ResponseWriter, *http.Request)
	RevokeInvite(http.ResponseWriter, *http.Request)
}

// registerKindleRoutes mounts Send to Kindle and invite administration. The
// mail account, every account's deliveries, other accounts' addresses and the
// invite codes are admin only. /auth/me/kindle and the library send act on the
// caller's own account and are on auth.RequesterAllowList. The public invite
// check and join routes are mounted inline next to /auth/setup.
func registerKindleRoutes(r chi.Router, h kindleRouteHandler, inv inviteAdminRouteHandler) {
	r.Get("/auth/me/kindle", h.GetMyKindle)
	r.Put("/auth/me/kindle", h.SetMyKindle)
	r.Post("/requests/library/{id}/send", h.SendLibraryBook)
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAdmin)
		r.Get("/kindle/mail", h.GetMailConfig)
		r.Put("/kindle/mail", h.SetMailConfig)
		r.Post("/kindle/mail/test", h.TestMail)
		r.Get("/kindle/deliveries", h.ListDeliveries)
		r.Put("/auth/users/{id}/kindle", h.SetUserKindle)
		r.Get("/invites", inv.ListInvites)
		r.Post("/invites", inv.CreateInvite)
		r.Delete("/invites/{code}", inv.RevokeInvite)
	})
}
