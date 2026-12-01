package api

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/labels/labelstest"
)

// labelClients returns signed-in admin and viewer clients for a handler
// with the subnet label API.
func labelClients(t *testing.T) (admin, viewer *client) {
	t.Helper()
	svc := labels.NewService(labelstest.NewStore(), labels.Options{})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h, _ := newTestHandlerWithAuth(nil, WithSubnetLabels(slog.New(slog.DiscardHandler), svc))
	admin = &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return admin, viewer
}

type labelJSON struct {
	ID          uint32   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Internal    bool     `json:"internal"`
	CIDRs       []string `json:"cidrs"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

type lookupJSON struct {
	Address string `json:"address"`
	Matches []struct {
		LabelID uint32 `json:"label_id"`
		Name    string `json:"name"`
		CIDR    string `json:"cidr"`
	} `json:"matches"`
}

func errorOf(t *testing.T, c *client, method, target, body string, status int) string {
	t.Helper()
	rec := c.do(method, target, body)
	expectStatus(t, rec, status)
	return decode[errorResponse](t, rec).Error
}

func TestSubnetLabelAccess(t *testing.T) {
	admin, viewer := labelClients(t)
	signedOut := &client{t: t, h: admin.h}

	rec := admin.do(http.MethodPost, "/api/subnet-labels", `{"name":"Office","cidrs":["10.0.0.0/8"]}`)
	expectStatus(t, rec, http.StatusCreated)
	id := strconv.FormatUint(uint64(decode[labelJSON](t, rec).ID), 10)

	reads := [][2]string{
		{http.MethodGet, "/api/subnet-labels"},
		{http.MethodGet, "/api/subnet-labels/" + id},
		{http.MethodGet, "/api/subnet-lookup?address=10.1.2.3"},
	}
	for _, r := range reads {
		expectStatus(t, signedOut.do(r[0], r[1], ""), http.StatusUnauthorized)
		expectStatus(t, viewer.do(r[0], r[1], ""), http.StatusOK)
	}

	writes := [][3]string{
		{http.MethodPost, "/api/subnet-labels", `{"name":"Lab","cidrs":["192.168.0.0/16"]}`},
		{http.MethodPatch, "/api/subnet-labels/" + id, `{"name":"HQ"}`},
		{http.MethodPost, "/api/subnet-labels/" + id + "/cidrs", `{"cidr":"172.16.0.0/12"}`},
		{http.MethodDelete, "/api/subnet-labels/" + id + "/cidrs/10.0.0.0/8", ""},
		{http.MethodDelete, "/api/subnet-labels/" + id, ""},
	}
	for _, w := range writes {
		expectStatus(t, signedOut.do(w[0], w[1], w[2]), http.StatusUnauthorized)
		expectStatus(t, viewer.do(w[0], w[1], w[2]), http.StatusForbidden)
	}

	// Nothing changed.
	rec = viewer.do(http.MethodGet, "/api/subnet-labels", "")
	got := decode[struct{ Labels []labelJSON }](t, rec).Labels
	if len(got) != 1 || got[0].Name != "Office" || len(got[0].CIDRs) != 1 {
		t.Errorf("labels after rejected writes: %+v", got)
	}
}

func TestSubnetLabelAPI(t *testing.T) {
	admin, _ := labelClients(t)

	rec := admin.do(http.MethodGet, "/api/subnet-labels", "")
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.String() != "{\"labels\":[]}\n" {
		t.Errorf("empty list = %s", rec.Body)
	}

	rec = admin.do(http.MethodPost, "/api/subnet-labels",
		`{"name":"Office","description":"HQ","cidrs":["10.0.0.0/8","2001:db8::/32"]}`)
	expectStatus(t, rec, http.StatusCreated)
	office := decode[labelJSON](t, rec)
	if office.ID == 0 || office.Name != "Office" || office.Description != "HQ" || !office.Internal || office.CreatedAt == "" {
		t.Errorf("created %+v", office)
	}
	officePath := "/api/subnet-labels/" + strconv.FormatUint(uint64(office.ID), 10)

	rec = admin.do(http.MethodPost, "/api/subnet-labels",
		`{"name":"Accounting","cidrs":["10.0.20.15/24", "::ffff:10.0.21.0/120"]}`)
	expectStatus(t, rec, http.StatusCreated)
	acct := decode[labelJSON](t, rec)
	if len(acct.CIDRs) != 2 || acct.CIDRs[0] != "10.0.20.0/24" || acct.CIDRs[1] != "10.0.21.0/24" {
		t.Errorf("networks not normalized: %v", acct.CIDRs)
	}
	acctPath := "/api/subnet-labels/" + strconv.FormatUint(uint64(acct.ID), 10)

	// Validation and conflicts.
	for _, tt := range []struct {
		body   string
		status int
		msg    string
	}{
		{`{"name":"office","cidrs":["192.168.0.0/16"]}`, http.StatusConflict, `a subnet label named "Office" already exists`},
		{`{"name":"Lab","cidrs":["10.0.20.0/24"]}`, http.StatusConflict, `10.0.20.0/24 already belongs to the subnet label "Accounting"`},
		{`{"name":"Lab","cidrs":["10.0.20.300/24"]}`, http.StatusBadRequest, `"10.0.20.300/24" is not a valid network; use a form such as 10.0.20.0/24 or 2001:db8:20::/48`},
		{`{"name":"Lab","cidrs":[]}`, http.StatusBadRequest, "add at least one network to the subnet label"},
		{`{"name":"Lab"}`, http.StatusBadRequest, "add at least one network to the subnet label"},
		{`{"cidrs":["192.168.0.0/16"]}`, http.StatusBadRequest, "enter a name for the subnet label"},
	} {
		if msg := errorOf(t, admin, http.MethodPost, "/api/subnet-labels", tt.body, tt.status); msg != tt.msg {
			t.Errorf("POST %s: error %q, want %q", tt.body, msg, tt.msg)
		}
	}

	// Rename keeps the ID and networks.
	rec = admin.do(http.MethodPatch, acctPath, `{"name":"Finance"}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[labelJSON](t, rec); got.ID != acct.ID || got.Name != "Finance" || len(got.CIDRs) != 2 {
		t.Errorf("renamed %+v", got)
	}
	// The internal flag can be cleared, at creation or later, and leaves
	// the rest alone.
	rec = admin.do(http.MethodPatch, acctPath, `{"internal":false}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[labelJSON](t, rec); got.Internal || got.Name != "Finance" || len(got.CIDRs) != 2 {
		t.Errorf("after clearing internal %+v", got)
	}
	rec = admin.do(http.MethodPost, "/api/subnet-labels", `{"name":"SaaS","internal":false,"cidrs":["198.51.100.0/24"]}`)
	expectStatus(t, rec, http.StatusCreated)
	saas := decode[labelJSON](t, rec)
	if saas.Internal {
		t.Errorf("created %+v, want not internal", saas)
	}
	expectStatus(t, admin.do(http.MethodDelete, "/api/subnet-labels/"+strconv.FormatUint(uint64(saas.ID), 10), ""), http.StatusNoContent)
	errorOf(t, admin, http.MethodPatch, acctPath, `{"name":"OFFICE"}`, http.StatusConflict)
	errorOf(t, admin, http.MethodPatch, acctPath, `{"cidrs":[]}`, http.StatusBadRequest)
	errorOf(t, admin, http.MethodPatch, "/api/subnet-labels/999", `{"name":"x"}`, http.StatusNotFound)
	errorOf(t, admin, http.MethodPatch, "/api/subnet-labels/abc", `{"name":"x"}`, http.StatusNotFound)
	errorOf(t, admin, http.MethodGet, "/api/subnet-labels/99999999999", "", http.StatusNotFound)

	// Lookup: most specific first.
	rec = admin.do(http.MethodGet, "/api/subnet-lookup?address=::ffff:10.0.20.15", "")
	expectStatus(t, rec, http.StatusOK)
	lookup := decode[lookupJSON](t, rec)
	if lookup.Address != "10.0.20.15" || len(lookup.Matches) != 2 ||
		lookup.Matches[0].Name != "Finance" || lookup.Matches[0].CIDR != "10.0.20.0/24" ||
		lookup.Matches[1].LabelID != office.ID || lookup.Matches[1].CIDR != "10.0.0.0/8" {
		t.Errorf("lookup = %+v", lookup)
	}
	rec = admin.do(http.MethodGet, "/api/subnet-lookup?address=192.0.2.1", "")
	expectStatus(t, rec, http.StatusOK)
	if body := rec.Body.String(); body != "{\"address\":\"192.0.2.1\",\"matches\":[]}\n" {
		t.Errorf("no match = %s", body)
	}
	errorOf(t, admin, http.MethodGet, "/api/subnet-lookup?address=nope", "", http.StatusBadRequest)
	errorOf(t, admin, http.MethodGet, "/api/subnet-lookup", "", http.StatusBadRequest)

	// Add and remove single networks, including an IPv6 network in the path.
	rec = admin.do(http.MethodPost, officePath+"/cidrs", `{"cidr":"2001:db8:ff::/48"}`)
	expectStatus(t, rec, http.StatusOK)
	if got := decode[labelJSON](t, rec); len(got.CIDRs) != 3 {
		t.Errorf("after add: %v", got.CIDRs)
	}
	errorOf(t, admin, http.MethodPost, officePath+"/cidrs", `{"cidr":"10.0.20.0/24"}`, http.StatusConflict)
	errorOf(t, admin, http.MethodPost, officePath+"/cidrs", `{"cidr":"bad"}`, http.StatusBadRequest)
	rec = admin.do(http.MethodDelete, officePath+"/cidrs/2001:db8:ff::/48", "")
	expectStatus(t, rec, http.StatusOK)
	if got := decode[labelJSON](t, rec); len(got.CIDRs) != 2 {
		t.Errorf("after remove: %v", got.CIDRs)
	}
	rec = admin.do(http.MethodDelete, officePath+"/cidrs/10.0.0.0%2F8", "")
	expectStatus(t, rec, http.StatusOK)
	errorOf(t, admin, http.MethodDelete, officePath+"/cidrs/2001:db8::/32", "", http.StatusBadRequest) // last network
	errorOf(t, admin, http.MethodDelete, officePath+"/cidrs/192.0.2.0/24", "", http.StatusNotFound)
	errorOf(t, admin, http.MethodDelete, officePath+"/cidrs/nope", "", http.StatusBadRequest)

	// Delete.
	expectStatus(t, admin.do(http.MethodDelete, acctPath, ""), http.StatusNoContent)
	expectStatus(t, admin.do(http.MethodGet, acctPath, ""), http.StatusNotFound)
	expectStatus(t, admin.do(http.MethodDelete, acctPath, ""), http.StatusNotFound)
	rec = admin.do(http.MethodGet, "/api/subnet-lookup?address=10.0.20.15", "")
	if lookup := decode[lookupJSON](t, rec); len(lookup.Matches) != 0 {
		t.Errorf("lookup after delete = %+v", lookup)
	}
}

func TestSubnetLabelMethodNotAllowed(t *testing.T) {
	admin, _ := labelClients(t)
	rec := admin.do(http.MethodPut, "/api/subnet-labels/1", `{}`)
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if allow := rec.Header().Get("Allow"); allow != "DELETE, GET, HEAD, PATCH" {
		t.Errorf("Allow = %q", allow)
	}
}
