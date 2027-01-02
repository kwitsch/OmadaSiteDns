// Package fakeomada is an Omada controller for tests, with the Open API and the web API. It knows one site with a gateway and two clients.
package fakeomada

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

// Logins and site that the controller accepts.
const (
	APIKey       = "AK-test"
	ClientID     = "test-client"
	ClientSecret = "test-secret"

	Username = "api"
	Password = "test-password"
	Site     = "Home"
)

const (
	token       = "token"
	accessToken = "AT-test"
)

// Controller answers the requests that omadaclient sends.
type Controller struct {
	http.Handler

	// Down makes every request fail.
	Down atomic.Bool

	loggedIn atomic.Bool
}

// LoggedIn reports whether a session of the web API is open.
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
		// A number as on a Fusion gateway; other controllers send a string.
		reply(w, 0, map[string]any{"omadacId": "cid", "apiVer": 3})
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

	c.addOpenAPI(mux)

	c.Handler = mux

	return c
}

// addOpenAPI adds the paths of the Open API with the same site.
func (c *Controller) addOpenAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /openapi/authorize/token", func(w http.ResponseWriter, r *http.Request) {
		var login map[string]string
		if err := json.NewDecoder(r.Body).Decode(&login); err != nil || c.Down.Load() ||
			r.FormValue("grant_type") != "client_credentials" || login["omadacId"] != "cid" ||
			login["client_id"] != ClientID || login["client_secret"] != ClientSecret {
			reply(w, -44106, nil)

			return
		}

		reply(w, 0, map[string]any{"accessToken": accessToken, "tokenType": "bearer", "expiresIn": 7200})
	})

	type object = map[string]any

	handle := func(path, version string, result any) {
		mux.HandleFunc("GET /openapi/v1/cid/"+path, func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if c.Down.Load() || auth != "Bearer "+APIKey && auth != "AccessToken="+accessToken {
				reply(w, -44113, nil)

				return
			}

			if r.Header.Get("Api-Version") != version {
				http.NotFound(w, r)

				return
			}

			reply(w, 0, result)
		})
	}
	list := func(rows ...object) object {
		return object{"totalRows": len(rows), "currentPage": 1, "currentSize": len(rows), "data": rows}
	}

	handle("sites", "", list(object{"siteId": "site1", "name": Site, "primary": true}))
	handle("sites/site1/lan-networks", "v2", list(
		object{"id": "n1", "name": "LAN", "purpose": 1, "vlan": 1, "gatewaySubnet": "192.0.2.1/24", "domain": "home"},
	))
	handle("sites/site1/clients", "", list(
		object{"name": "Laptop", "mac": "00-00-5E-00-53-01", "ip": "192.0.2.10"},
		object{"name": "Bücher Regal", "mac": "00-00-5E-00-53-02", "ip": "192.0.2.11"},
	))
	handle("sites/site1/devices", "", list(object{"type": "gateway", "mac": "00-00-5E-00-53-00", "name": "Router"}))
	handle("sites/site1/gateways/00-00-5E-00-53-00", "", object{"mac": "00-00-5E-00-53-00", "ip": "192.0.2.1"})
	handle("sites/site1/gateways/00-00-5E-00-53-00/lan-status", "", []object{{"lanName": "LAN", "vlan": 1, "ip": "192.0.2.1"}})
}

func reply(w http.ResponseWriter, code int, result any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": code, "msg": "", "result": result})
}
