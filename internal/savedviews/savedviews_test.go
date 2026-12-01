package savedviews_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/savedviews"
	"github.com/jlbyh2o/Flowalyzer/internal/savedviews/savedviewstest"
)

func TestValidateState(t *testing.T) {
	valid := []struct{ in, want string }{
		{`{"version":1,"search":{}}`, `{"version":1,"search":{}}`},
		{
			"{ \"version\": 1,\n \"search\": {\"f\": \"service = https\", \"r\": \"7d\", \"n\": 20, \"ig\": 1, \"x\": true, \"g\": [\"a\", \"b\"]} }",
			`{"version":1,"search":{"f":"service = https","r":"7d","n":20,"ig":1,"x":true,"g":["a","b"]}}`,
		},
		{`{"search":{"from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"},"version":1}`, `{"search":{"from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"},"version":1}`},
	}
	for _, tc := range valid {
		got, err := savedviews.ValidateState(json.RawMessage(tc.in))
		if err != nil {
			t.Errorf("ValidateState(%s): %v", tc.in, err)
			continue
		}
		if string(got) != tc.want {
			t.Errorf("ValidateState(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}

	invalid := map[string]string{
		"empty":            ``,
		"not json":         `{"version":1,`,
		"null":             `null`,
		"array":            `[1]`,
		"string":           `"x"`,
		"trailing":         `{"version":1,"search":{}} {}`,
		"no version":       `{"search":{}}`,
		"string version":   `{"version":"1","search":{}}`,
		"future version":   `{"version":2,"search":{}}`,
		"fraction version": `{"version":1.5,"search":{}}`,
		"no search":        `{"version":1}`,
		"search not obj":   `{"version":1,"search":"f=x"}`,
		"unknown member":   `{"version":1,"search":{},"extra":1}`,
		"nested object":    `{"version":1,"search":{"f":{"a":1}}}`,
		"null param":       `{"version":1,"search":{"f":null}}`,
		"nested array":     `{"version":1,"search":{"g":[["a"]]}}`,
		"bad param name":   `{"version":1,"search":{"<script>":"x"}}`,
		"empty param name": `{"version":1,"search":{"":"x"}}`,
		"too large":        `{"version":1,"search":{"f":"` + strings.Repeat("a", savedviews.MaxStateBytes) + `"}}`,
	}
	for name, in := range invalid {
		_, err := savedviews.ValidateState(json.RawMessage(in))
		if _, ok := errors.AsType[*savedviews.ValidationError](err); !ok {
			t.Errorf("%s: ValidateState(%.60s) error = %v, want a validation error", name, in, err)
		}
	}

	// Many parameters and long lists are rejected.
	params := map[string]any{}
	for i := range 65 {
		params["p"+strings.Repeat("x", i%30)+string(rune('a'+i%26))+string(rune('a'+i/26))] = "v"
	}
	raw, _ := json.Marshal(map[string]any{"version": 1, "search": params})
	if _, err := savedviews.ValidateState(raw); err == nil {
		t.Error("65 search parameters were accepted")
	}
	raw, _ = json.Marshal(map[string]any{"version": 1, "search": map[string]any{"g": make([]int, 101)}})
	if _, err := savedviews.ValidateState(raw); err == nil {
		t.Error("a list of 101 items was accepted")
	}
}

func TestCleanName(t *testing.T) {
	if got, err := savedviews.CleanName("  Top talkers  "); err != nil || got != "Top talkers" {
		t.Errorf(`CleanName = %q, %v; want "Top talkers"`, got, err)
	}
	for _, bad := range []string{"", "   ", "a\nb", strings.Repeat("x", savedviews.MaxNameLength+1), "\xff"} {
		if _, err := savedviews.CleanName(bad); err == nil {
			t.Errorf("CleanName(%q) accepted", bad)
		}
	}
}

func TestMemoryStore(t *testing.T) {
	store := savedviewstest.NewStore()
	exerciseService(t, store, [3]int64{1, 2, 3}, store.DeleteOwner)
}

func sameJSON(got json.RawMessage, want string) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
}

func state(search string) json.RawMessage {
	return json.RawMessage(`{"version":1,"search":` + search + `}`)
}

// exerciseService checks the service's rules against a store. users are
// two viewers (alice and bob) and an admin; deleteUser deletes alice's
// account.
func exerciseService(t *testing.T, store savedviews.Store, users [3]int64, deleteUser func(int64)) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	svc := savedviews.NewService(store, savedviews.Options{Now: func() time.Time { return now }})
	alice := savedviews.Actor{UserID: users[0]}
	bob := savedviews.Actor{UserID: users[1]}
	admin := savedviews.Actor{UserID: users[2], Admin: true}

	mine, err := svc.Create(ctx, alice, " Top talkers ", false, state(`{"r": "7d"}`))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if mine.Name != "Top talkers" || mine.Shared || !mine.OwnedBy(alice.UserID) ||
		!sameJSON(mine.State, `{"version":1,"search":{"r":"7d"}}`) ||
		!mine.CreatedAt.Equal(now) {
		t.Errorf("created %+v (state %s)", mine, mine.State)
	}
	shared, err := svc.Create(ctx, alice, "Office", true, state(`{"f":"service = https"}`))
	if err != nil {
		t.Fatalf("Create shared: %v", err)
	}
	ids := []int64{mine.ID, shared.ID}

	// Names are unique per owner, ignoring case.
	if _, err := svc.Create(ctx, alice, "TOP TALKERS", true, state(`{}`)); !errors.Is(err, savedviews.ErrNameTaken) {
		t.Errorf("duplicate name: %v, want ErrNameTaken", err)
	}
	bobs, err := svc.Create(ctx, bob, "top talkers", false, state(`{}`))
	if err != nil {
		t.Fatalf("another owner's duplicate name: %v", err)
	}
	ids = append(ids, bobs.ID)
	if _, err := svc.Update(ctx, alice, shared.ID, savedviews.Update{Name: new("Top Talkers")}); !errors.Is(err, savedviews.ErrNameTaken) {
		t.Errorf("rename to a taken name: %v, want ErrNameTaken", err)
	}

	// Validation.
	if _, err := svc.Create(ctx, alice, "", false, state(`{}`)); err == nil {
		t.Error("empty name accepted")
	}
	if _, err := svc.Create(ctx, alice, "Bad", false, json.RawMessage(`{"version":9,"search":{}}`)); err == nil {
		t.Error("unsupported state version accepted")
	}
	if _, err := svc.Update(ctx, alice, mine.ID, savedviews.Update{State: json.RawMessage(`null`)}); err == nil {
		t.Error("null state accepted")
	}

	// Lists: your own views and everyone's shared ones.
	listed := func(a savedviews.Actor) []int64 {
		t.Helper()
		vs, err := svc.List(ctx, a)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var out []int64
		for _, v := range vs {
			if slices.Contains(ids, v.ID) {
				out = append(out, v.ID)
			}
		}
		return out
	}
	if got, want := listed(alice), []int64{shared.ID, mine.ID}; !slices.Equal(got, want) {
		t.Errorf("alice lists %v, want %v", got, want)
	}
	if got, want := listed(bob), []int64{shared.ID, bobs.ID}; !slices.Equal(got, want) {
		t.Errorf("bob lists %v, want %v", got, want)
	}
	if got, want := listed(admin), []int64{shared.ID}; !slices.Equal(got, want) {
		t.Errorf("admin lists %v, want %v", got, want)
	}

	// Another user's personal view is hidden, even from admins.
	for _, a := range []savedviews.Actor{bob, admin} {
		if _, err := svc.Get(ctx, a, mine.ID); !errors.Is(err, savedviews.ErrNotFound) {
			t.Errorf("user %d gets a personal view: %v", a.UserID, err)
		}
		if _, err := svc.Update(ctx, a, mine.ID, savedviews.Update{Name: new("Mine")}); !errors.Is(err, savedviews.ErrNotFound) {
			t.Errorf("user %d updates a personal view: %v", a.UserID, err)
		}
		if err := svc.Delete(ctx, a, mine.ID); !errors.Is(err, savedviews.ErrNotFound) {
			t.Errorf("user %d deletes a personal view: %v", a.UserID, err)
		}
	}
	if _, err := svc.Get(ctx, alice, 1<<40); !errors.Is(err, savedviews.ErrNotFound) {
		t.Errorf("missing view: %v", err)
	}

	// A viewer sees but can't change another user's shared view.
	if _, err := svc.Get(ctx, bob, shared.ID); err != nil {
		t.Errorf("bob gets a shared view: %v", err)
	}
	if _, err := svc.Update(ctx, bob, shared.ID, savedviews.Update{State: state(`{}`)}); !errors.Is(err, savedviews.ErrForbidden) {
		t.Errorf("bob updates alice's shared view: %v, want ErrForbidden", err)
	}
	if err := svc.Delete(ctx, bob, shared.ID); !errors.Is(err, savedviews.ErrForbidden) {
		t.Errorf("bob deletes alice's shared view: %v, want ErrForbidden", err)
	}

	// The owner has full control.
	now = now.Add(time.Minute)
	got, err := svc.Update(ctx, alice, mine.ID, savedviews.Update{
		Name: new("Busiest hosts"), Shared: new(true), State: state(`{"r":"30d"}`),
	})
	if err != nil {
		t.Fatalf("owner update: %v", err)
	}
	if got.Name != "Busiest hosts" || !got.Shared || !strings.Contains(string(got.State), "30d") ||
		!got.UpdatedAt.Equal(now) || !got.CreatedAt.Equal(mine.CreatedAt) {
		t.Errorf("updated %+v (state %s)", got, got.State)
	}
	if _, err := svc.Update(ctx, alice, mine.ID, savedviews.Update{Shared: new(false)}); err != nil {
		t.Fatalf("owner unshares: %v", err)
	}

	// An admin can rename, save over, and delete any shared view, but only
	// its owner can share or unshare it.
	if got, err := svc.Update(ctx, admin, shared.ID, savedviews.Update{Name: new("Office HTTPS")}); err != nil || got.Name != "Office HTTPS" || !got.OwnedBy(alice.UserID) {
		t.Errorf("admin renames a shared view: %+v, %v", got, err)
	}
	if _, err := svc.Update(ctx, admin, shared.ID, savedviews.Update{Shared: new(false)}); !errors.Is(err, savedviews.ErrShareOwnerOnly) || !errors.Is(err, savedviews.ErrForbidden) {
		t.Errorf("admin unshares a shared view: %v, want ErrShareOwnerOnly", err)
	}
	if _, err := svc.Update(ctx, admin, shared.ID, savedviews.Update{Shared: new(true), State: state(`{"r":"1h"}`)}); err != nil {
		t.Errorf("admin saves over a shared view, leaving it shared: %v", err)
	}
	// The owner's names are unique even when an admin renames.
	if _, err := svc.Update(ctx, admin, shared.ID, savedviews.Update{Name: new("busiest HOSTS")}); !errors.Is(err, savedviews.ErrNameTaken) ||
		!strings.Contains(err.Error(), "owner already has") {
		t.Errorf("admin renames to the owner's other name: %v", err)
	}

	// The limit on views per owner is checked with the insert.
	if _, err := store.CreateView(ctx, savedviews.NewView{Name: "One too many", OwnerID: bob.UserID, State: state(`{}`)}, 1, now); !errors.Is(err, savedviews.ErrLimit) {
		t.Errorf("view over the limit: %v, want ErrLimit", err)
	}
	if err := svc.Delete(ctx, admin, bobs.ID); !errors.Is(err, savedviews.ErrNotFound) {
		t.Errorf("admin deletes bob's personal view: %v", err)
	}
	if err := svc.Delete(ctx, bob, bobs.ID); err != nil {
		t.Errorf("bob deletes his view: %v", err)
	}
	if err := svc.Delete(ctx, bob, bobs.ID); !errors.Is(err, savedviews.ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}

	// Deleting alice deletes her personal view and keeps the shared one,
	// with no owner, for admins to manage.
	deleteUser(alice.UserID)
	if _, err := svc.Get(ctx, bob, mine.ID); !errors.Is(err, savedviews.ErrNotFound) {
		t.Errorf("personal view of a deleted user: %v", err)
	}
	orphan, err := svc.Get(ctx, bob, shared.ID)
	if err != nil || orphan.OwnerID != nil {
		t.Fatalf("shared view of a deleted user: %+v, %v", orphan, err)
	}
	if _, err := svc.Update(ctx, bob, shared.ID, savedviews.Update{Name: new("x")}); !errors.Is(err, savedviews.ErrForbidden) {
		t.Errorf("viewer changes an orphaned view: %v", err)
	}
	if _, err := svc.Update(ctx, admin, shared.ID, savedviews.Update{Shared: new(false)}); !errors.Is(err, savedviews.ErrForbidden) {
		t.Errorf("an orphaned view was unshared: %v", err)
	}
	if _, err := svc.Update(ctx, admin, shared.ID, savedviews.Update{State: state(`{"r":"24h"}`)}); err != nil {
		t.Errorf("admin updates an orphaned view: %v", err)
	}
	if err := svc.Delete(ctx, admin, shared.ID); err != nil {
		t.Errorf("admin deletes an orphaned view: %v", err)
	}
}
