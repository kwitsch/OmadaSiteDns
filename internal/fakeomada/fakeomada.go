// Package fakeomada is an Omada controller for tests. It knows one site with a gateway and two clients.
package fakeomada

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// Login and site that the controller accepts.
const (
	Username = "api"
	Password = "test-password"
	Site     = "Home"
)

const token = "token"

// Controller answers the requests that omadaclient sends.
type Controller struct {
	http.Handler

	// Down makes every request fail.
	Down atomic.Bool

	loggedIn atomic.Bool
}

// LoggedIn reports whether a session is open.
func (c *Controller) LoggedIn() bool {
	return c.loggedIn.Load()
}

// New returns a controller without a session.
func New() *Controller {
	c := &Controller{}
	mux := http.NewServeMux()

	handle := func(pattern string, result any) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if c.Down.Load() || !c.loggedIn.Load() || r.Header.Get("Csrf-Token") != token {
				reply(w, -1200, nil)

				return
			}

			reply(w, 0, result)
		})
	}

	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 0, map[string]any{"omadacId": "cid"})
	})
	mux.HandleFunc("GET /cid/api/v2/loginStatus", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 0, map[string]any{"login": c.loggedIn.Load()})
	})
	mux.HandleFunc("POST /cid/api/v2/login", func(w http.ResponseWriter, r *http.Request) {
		var login struct{ Username, Password string }
		if err := json.NewDecoder(r.Body).Decode(&login); err != nil || login.Username != Username || login.Password != Password {
			reply(w, -30109, nil)

			return
		}

		c.loggedIn.Store(true)
		reply(w, 0, map[string]any{"token": token})
	})
	mux.HandleFunc("POST /cid/api/v2/logout", func(w http.ResponseWriter, _ *http.Request) {
		c.loggedIn.Store(false)
		reply(w, 0, nil)
	})

	type object = map[string]any

	list := func(rows ...object) object {
		return object{"totalRows": len(rows), "currentPage": 1, "data": rows}
	}
	site := "GET /cid/api/v2/sites/site1/"

	handle("GET /cid/api/v2/users/current", object{"privilege": object{"sites": []object{{"key": "site1", "name": Site}}}})
	handle(site+"setting/lan/networks", list(
		object{"name": "LAN", "site": "site1", "gatewaySubnet": "192.0.2.1/24", "domain": "home"},
	))
	handle(site+"clients", list(
		object{"name": "Laptop", "mac": "00-00-5E-00-53-01", "ip": "192.0.2.10"},
		object{"name": "Bücher Regal", "mac": "00-00-5E-00-53-02", "ip": "192.0.2.11"},
	))
	handle(site+"devices", []object{{"type": "gateway", "mac": "00-00-5E-00-53-00", "name": "Router", "site": "site1"}})
	handle(site+"gateways/00-00-5E-00-53-00", object{"lanClientStats": []object{{"lanName": "LAN", "ip": "192.0.2.1"}}})

	c.Handler = mux

	return c
}

func reply(w http.ResponseWriter, code int, result any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": code, "msg": "", "result": result})
}
