package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/savedviews"
	"github.com/jlbyh2o/Flowalyzer/internal/savedviews/savedviewstest"
)

type viewJSON struct {
	ID        int64          `json:"id"`
	Name      string         `json:"name"`
	OwnerID   *int64         `json:"owner_id"`
	OwnerName string         `json:"owner_name"`
	Shared    bool           `json:"shared"`
	State     map[string]any `json:"state"`
	Mine      bool           `json:"mine"`
	CanEdit   bool           `json:"can_edit"`
}

// viewClients returns signed-in clients for an admin and two viewers
// (alice, and bob with the display name "Bob B") for a handler with the
// saved view API.
func viewClients(t *testing.T, extra ...Option) (admin, alice, bob *client) {
	t.Helper()
	svc := savedviews.NewService(savedviewstest.NewStore(), savedviews.Options{})
	h, _ := newTestHandlerWithAuth(nil, append(extra, WithSavedViews(slog.New(slog.DiscardHandler), svc))...)
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	login := func(username, displayName string) *client {
		expectStatus(t, admin.do(http.MethodPost, "/api/users",
			`{"username":"`+username+`","display_name":"`+displayName+`","password":"`+viewerPassword+`","role":"viewer"}`),
			http.StatusCreated)
		c := &client{t: t, h: h}
		expectStatus(t, c.do(http.MethodPost, "/api/auth/login",
			`{"username":"`+username+`","password":"`+viewerPassword+`"}`), http.StatusOK)
		return c
	}
	return admin, login("alice", ""), login("bob", "Bob B")
}

const viewState = `{"version":1,"search":{"f":"service = https","r":"7d","n":20}}`

func createView(t *testing.T, c *client, name string, shared bool) viewJSON {
	t.Helper()
	rec := c.do(http.MethodPost, "/api/saved-views",
		`{"name":"`+name+`","shared":`+strconv.FormatBool(shared)+`,"state":`+viewState+`}`)
	expectStatus(t, rec, http.StatusCreated)
	return decode[viewJSON](t, rec)
}

func viewPath(v viewJSON) string {
	return "/api/saved-views/" + strconv.FormatInt(v.ID, 10)
}

func TestSavedViewAccess(t *testing.T) {
	admin, alice, bob := viewClients(t)
	signedOut := &client{t: t, h: admin.h}

	expectStatus(t, signedOut.do(http.MethodGet, "/api/saved-views", ""), http.StatusUnauthorized)
	expectStatus(t, signedOut.do(http.MethodPost, "/api/saved-views",
		`{"name":"x","state":`+viewState+`}`), http.StatusUnauthorized)
	// Changes from another site are rejected before they reach the API.
	expectStatus(t, bob.do(http.MethodPost, "/api/saved-views",
		`{"name":"x","state":`+viewState+`}`, "Sec-Fetch-Site", "cross-site"), http.StatusForbidden)

	personal := createView(t, alice, "Top talkers", false)
	if !personal.Mine || !personal.CanEdit || personal.Shared || personal.OwnerName != "alice" ||
		personal.State["version"] != float64(1) {
		t.Errorf("created %+v", personal)
	}
	shared := createView(t, bob, "Office", true)

	list := func(c *client) map[string]viewJSON {
		t.Helper()
		rec := c.do(http.MethodGet, "/api/saved-views", "")
		expectStatus(t, rec, http.StatusOK)
		out := map[string]viewJSON{}
		for _, v := range decode[savedViewsResponseJSON](t, rec).Views {
			out[v.Name] = v
		}
		return out
	}
	if got := list(alice); len(got) != 2 || got["Office"].Mine || got["Office"].CanEdit ||
		got["Office"].OwnerName != "Bob B" || !got["Top talkers"].Mine {
		t.Errorf("alice lists %+v", got)
	}
	if got := list(admin); len(got) != 1 || !got["Office"].CanEdit || got["Office"].Mine {
		t.Errorf("admin lists %+v", got)
	}

	// Personal views are hidden from others, admins included.
	for _, c := range []*client{bob, admin} {
		expectStatus(t, c.do(http.MethodGet, viewPath(personal), ""), http.StatusNotFound)
		expectStatus(t, c.do(http.MethodPatch, viewPath(personal), `{"name":"x"}`), http.StatusNotFound)
		expectStatus(t, c.do(http.MethodDelete, viewPath(personal), ""), http.StatusNotFound)
	}
	// Viewers can see but not change others' shared views.
	expectStatus(t, alice.do(http.MethodGet, viewPath(shared), ""), http.StatusOK)
	expectStatus(t, alice.do(http.MethodPatch, viewPath(shared), `{"name":"Mine now"}`), http.StatusForbidden)
	expectStatus(t, alice.do(http.MethodDelete, viewPath(shared), ""), http.StatusForbidden)

	// Admins can change and delete shared views.
	rec := admin.do(http.MethodPatch, viewPath(shared), `{"name":"Office HTTPS","state":{"version":1,"search":{"r":"24h"}}}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[viewJSON](t, rec); got.Name != "Office HTTPS" || got.OwnerName != "Bob B" ||
		got.State["search"].(map[string]any)["r"] != "24h" || got.Mine || !got.CanEdit {
		t.Errorf("admin updated %+v", got)
	}

	// Only owners can share or stop sharing.
	if msg := errorOf(t, admin, http.MethodPatch, viewPath(shared), `{"shared":false}`, http.StatusForbidden); !strings.Contains(msg, "only the view's owner") {
		t.Errorf("admin unshares: %q", msg)
	}

	// Owners have full control.
	rec = alice.do(http.MethodPatch, viewPath(personal), `{"shared":true}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[viewJSON](t, rec); !got.Shared || got.Name != "Top talkers" {
		t.Errorf("shared %+v", got)
	}
	expectStatus(t, alice.do(http.MethodDelete, viewPath(personal), ""), http.StatusNoContent)
	expectStatus(t, admin.do(http.MethodDelete, viewPath(shared), ""), http.StatusNoContent)
	expectStatus(t, bob.do(http.MethodGet, viewPath(shared), ""), http.StatusNotFound)
}

type savedViewsResponseJSON struct {
	Views []viewJSON `json:"views"`
}

func TestSavedViewValidation(t *testing.T) {
	_, alice, _ := viewClients(t)
	v := createView(t, alice, "Top talkers", false)

	cases := []struct {
		method, target, body string
		status               int
		message              string
	}{
		{http.MethodPost, "/api/saved-views", `{"name":" ","state":` + viewState + `}`, http.StatusBadRequest, "enter a name"},
		{http.MethodPost, "/api/saved-views", `{"name":"x"}`, http.StatusBadRequest, "state is missing"},
		{http.MethodPost, "/api/saved-views", `{"name":"x","state":{"version":2,"search":{}}}`, http.StatusBadRequest, "not supported"},
		{http.MethodPost, "/api/saved-views", `{"name":"x","state":{"version":1,"search":{"f":{"a":1}}}}`, http.StatusBadRequest, "must be a string"},
		{http.MethodPost, "/api/saved-views", `{"name":"x","state":{"version":1,"search":{"f":"` + strings.Repeat("a", 17<<10) + `"}}}`, http.StatusBadRequest, "too large"},
		{http.MethodPost, "/api/saved-views", `{"name":"TOP TALKERS","state":` + viewState + `}`, http.StatusConflict, "already exists"},
		{http.MethodPatch, viewPath(v), `{"state":null}`, http.StatusBadRequest, "JSON object"},
		{http.MethodPatch, "/api/saved-views/abc", `{"name":"x"}`, http.StatusNotFound, "not found"},
		{http.MethodPatch, "/api/saved-views/0", `{"name":"x"}`, http.StatusNotFound, "not found"},
		{http.MethodGet, "/api/saved-views/999", "", http.StatusNotFound, "not found"},
	}
	for _, tc := range cases {
		if msg := errorOf(t, alice, tc.method, tc.target, tc.body, tc.status); !strings.Contains(msg, tc.message) {
			t.Errorf("%s %s %.60s: %q, want it to contain %q", tc.method, tc.target, tc.body, msg, tc.message)
		}
	}
	expectStatus(t, alice.do(http.MethodPut, "/api/saved-views", ""), http.StatusMethodNotAllowed)
}
