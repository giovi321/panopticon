package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/mcptoken"
	"github.com/giovi321/panopticon/internal/store"
)

func foldersRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, nil)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Map: r.m, Folders: r.db}).Handler()
	return r
}

// newFolder creates a folder over the API; parent is a JSON id or "null".
func newFolder(t *testing.T, r *rig, parent, name string) store.Folder {
	t.Helper()
	w := r.do("POST", "/api/folders", fmt.Sprintf(`{"screen":"checks","parentId":%s,"name":%q}`, parent, name))
	if w.Code != 200 {
		t.Fatalf("create %s = %d %s", name, w.Code, w.Body)
	}
	return decode[store.Folder](t, w)
}

func listFolders(t *testing.T, r *rig) api.FolderList {
	t.Helper()
	w := r.do("GET", "/api/folders?screen=checks", "")
	if w.Code != 200 {
		t.Fatalf("list = %d %s", w.Code, w.Body)
	}
	return decode[api.FolderList](t, w)
}

func findFolder(t *testing.T, l api.FolderList, id int64) store.Folder {
	t.Helper()
	for _, f := range l.Folders {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("folder %d not listed: %+v", id, l.Folders)
	return store.Folder{}
}

func placeItem(t *testing.T, r *rig, ref, folder string) {
	t.Helper()
	w := r.do("PUT", "/api/folders/items", fmt.Sprintf(`{"screen":"checks","itemRefs":[%q],"folderId":%s}`, ref, folder))
	if w.Code != http.StatusNoContent {
		t.Fatalf("place %s = %d %s", ref, w.Code, w.Body)
	}
}

func TestFoldersAPIFlow(t *testing.T) {
	r := foldersRig(t)
	if w := r.do("GET", "/api/folders?screen=checks", ""); strings.TrimSpace(w.Body.String()) != `{"folders":[],"items":{}}` {
		t.Errorf("empty list = %d %s", w.Code, w.Body)
	}
	w := r.do("POST", "/api/folders", `{"screen":"checks","parentId":null,"name":"Infrastructure"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"parentId":null`) {
		t.Fatalf("create = %d %s", w.Code, w.Body)
	}
	top := decode[store.Folder](t, w)
	if top.ID == 0 || top.Name != "Infrastructure" {
		t.Fatalf("created %+v", top)
	}
	child := newFolder(t, r, fmt.Sprint(top.ID), "Access")
	if child.ParentID == nil || *child.ParentID != top.ID {
		t.Fatalf("child %+v", child)
	}
	placeItem(t, r, "host1/ssh", fmt.Sprint(child.ID))
	l := listFolders(t, r)
	if len(l.Folders) != 2 || len(l.Items) != 1 || l.Items["host1/ssh"] != child.ID {
		t.Fatalf("list = %+v", l)
	}

	path := fmt.Sprintf("/api/folders/%d", child.ID)
	w = r.do("PATCH", path, `{"name":"Remote access"}`)
	if w.Code != 200 || decode[store.Folder](t, w).Name != "Remote access" {
		t.Errorf("rename = %d %s", w.Code, w.Body)
	}
	w = r.do("PATCH", path, `{"parentId":null}`)
	if w.Code != 200 || decode[store.Folder](t, w).ParentID != nil {
		t.Errorf("move to top = %d %s", w.Code, w.Body)
	}
	if f := findFolder(t, listFolders(t, r), child.ID); f.ParentID != nil || f.Name != "Remote access" {
		t.Errorf("after move %+v", f)
	}
	if w := r.do("DELETE", path, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	if l := listFolders(t, r); len(l.Folders) != 1 || len(l.Items) != 0 {
		t.Errorf("after delete %+v", l)
	}
}

func TestFoldersAPINullUnfiles(t *testing.T) {
	r := foldersRig(t)
	f := newFolder(t, r, "null", "Infrastructure")
	placeItem(t, r, "host1/ssh", fmt.Sprint(f.ID))
	placeItem(t, r, "host1/ssh", "null")
	if l := listFolders(t, r); len(l.Items) != 0 {
		t.Errorf("items = %v", l.Items)
	}
}

func TestFoldersAPIErrorsInWords(t *testing.T) {
	r := foldersRig(t)
	ids := []int64{}
	parent := "null"
	for level := 1; level <= 6; level++ {
		f := newFolder(t, r, parent, fmt.Sprintf("level%d", level))
		ids = append(ids, f.ID)
		parent = fmt.Sprint(f.ID)
	}
	at := func(i int) string { return fmt.Sprintf("/api/folders/%d", ids[i]) }
	for _, c := range []struct {
		method, path, body string
		code               int
		words              string
	}{
		{"POST", "/api/folders", `{"screen":"checks","parentId":null,"name":"LEVEL1"}`, 409, "a folder with that name is already in this folder"},
		{"POST", "/api/folders", `{"screen":"checks","parentId":` + parent + `,"name":"level7"}`, 400, "folders nest at most 6 levels deep"},
		{"PATCH", at(0), `{"parentId":` + fmt.Sprint(ids[1]) + `}`, 400, "a folder cannot move into itself or into a folder inside it"},
		{"PATCH", "/api/folders/999", `{"name":"x"}`, 404, "folder not found"},
		{"DELETE", "/api/folders/999", "", 404, "folder not found"},
		{"PATCH", at(0), `{"name":" "}`, 400, "a folder name is 1 to 80 characters"},
		{"GET", "/api/folders?screen=maps", "", 400, "screen must be checks or rules"},
		{"PUT", "/api/folders/items", `{"screen":"checks","itemRefs":[],"folderId":null}`, 400, "item refs: give 1 to 500, each a check node/id or a rule id"},
	} {
		w := r.do(c.method, c.path, c.body)
		if w.Code != c.code {
			t.Errorf("%s %s %s = %d %s", c.method, c.path, c.body, w.Code, w.Body)
			continue
		}
		if got := decode[map[string]string](t, w)["error"]; got != c.words {
			t.Errorf("%s %s %s: error %q, want %q", c.method, c.path, c.body, got, c.words)
		}
	}
	for _, c := range [][2]string{
		{"POST", "/api/folders"}, {"PATCH", at(0)}, {"PUT", "/api/folders/items"},
	} {
		w := r.do(c[0], c[1], `{"colour":"red"}`)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "unknown field") {
			t.Errorf("unknown field %s %s = %d %s", c[0], c[1], w.Code, w.Body)
		}
	}
	for _, c := range []struct{ body, words string }{
		{`{"screen":"checks","itemRefs":["host1/ssh"]}`, "folderId is required; null unfiles"},
		{`{"screen":"checks","itemRefs":["host1/ssh"],"folderId":"top"}`, "body: folderId must be a folder id or null"},
	} {
		w := r.do("PUT", "/api/folders/items", c.body)
		if w.Code != 400 || !strings.HasSuffix(decode[map[string]string](t, w)["error"], c.words) {
			t.Errorf("PUT %s = %d %s", c.body, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{"parentId":"top"}`, `{"parentId":1.5}`} {
		if w := r.do("PATCH", at(1), body); w.Code != 400 {
			t.Errorf("PATCH %s = %d %s", body, w.Code, w.Body)
		}
	}
}

func TestFoldersAPIPatchParentAbsentKeepsParent(t *testing.T) {
	r := foldersRig(t)
	top := newFolder(t, r, "null", "Infrastructure")
	child := newFolder(t, r, fmt.Sprint(top.ID), "Access")
	w := r.do("PATCH", fmt.Sprintf("/api/folders/%d", child.ID), `{"name":"x"}`)
	if w.Code != 200 {
		t.Fatalf("patch = %d %s", w.Code, w.Body)
	}
	f := findFolder(t, listFolders(t, r), child.ID)
	if f.Name != "x" || f.ParentID == nil || *f.ParentID != top.ID {
		t.Errorf("after rename %+v", f)
	}
}

func TestFoldersAPIOff(t *testing.T) {
	r := newRig(t, nil)
	for _, x := range [][3]string{
		{"GET", "/api/folders?screen=checks", ""}, {"POST", "/api/folders", `{}`}, {"PATCH", "/api/folders/1", `{}`},
		{"DELETE", "/api/folders/1", ""}, {"PUT", "/api/folders/items", `{}`},
	} {
		w := r.do(x[0], x[1], x[2])
		if w.Code != http.StatusServiceUnavailable || decode[map[string]string](t, w)["error"] != "folders are off" {
			t.Errorf("%s %s = %d %s", x[0], x[1], w.Code, w.Body)
		}
	}
}

func TestFoldersRoutesRoles(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a, err := auth.New(t.Context(), config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	session := func(name, role string) []*http.Cookie {
		if _, err := db.CreateUser(store.User{Username: name, Source: "local", Role: role}); err != nil {
			t.Fatal(err)
		}
		login := httptest.NewRecorder()
		if err := a.StartSession(login, httptest.NewRequest("POST", "/", nil), name, "local"); err != nil {
			t.Fatal(err)
		}
		return login.Result().Cookies()
	}
	viewer, admin := session("sam", "viewer"), session("alex", "admin")
	tokens := &mcptoken.Service{Store: db, Now: func() time.Time { return now }}
	_, token, err := tokens.Create("agent1", "alex")
	if err != nil {
		t.Fatal(err)
	}

	r := newRig(t, a)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return now }, Engine: r.eng, Folders: r.db, Auth: a, MCPTokens: tokens}).Handler()
	as := func(cookies []*http.Cookie, bearer, method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w.Code
	}
	const read = "/api/folders?screen=checks"
	// The admin's writes run in this order on an empty database: folder 1 is
	// created, renamed, given an item and deleted.
	writes := []struct {
		method, path, body string
		admin              int
	}{
		{"POST", "/api/folders", `{"screen":"checks","parentId":null,"name":"Infrastructure"}`, 200},
		{"PATCH", "/api/folders/1", `{"name":"Remote access"}`, 200},
		{"PUT", "/api/folders/items", `{"screen":"checks","itemRefs":["host1/ssh"],"folderId":1}`, 204},
		{"DELETE", "/api/folders/1", "", 204},
	}
	if got := as(viewer, "", "GET", read, ""); got != 200 {
		t.Errorf("viewer GET = %d", got)
	}
	for _, x := range writes {
		if got := as(viewer, "", x.method, x.path, x.body); got != http.StatusForbidden {
			t.Errorf("viewer %s %s = %d", x.method, x.path, got)
		}
		if got := as(nil, token, x.method, x.path, x.body); got != http.StatusUnauthorized {
			t.Errorf("token %s %s = %d", x.method, x.path, got)
		}
	}
	if got := as(nil, token, "GET", read, ""); got != http.StatusUnauthorized {
		t.Errorf("token GET = %d", got)
	}
	if folders, _, err := r.db.Folders("checks"); err != nil || len(folders) != 0 {
		t.Fatalf("refused requests reached the store: %v %v", folders, err)
	}
	for _, x := range writes {
		if got := as(admin, "", x.method, x.path, x.body); got != x.admin {
			t.Errorf("admin %s %s = %d", x.method, x.path, got)
		}
	}
}
