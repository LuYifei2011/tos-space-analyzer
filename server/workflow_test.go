package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
)

// Exercise the mounted API, App Kit share checks and paged TOS protocol together.
// Permission revocation must invalidate already indexed paths, even if user A's
// TOS session remains valid. Another signed-in session never gains access by ID.
func TestCrossShareWorkflow(t *testing.T) {
	var revoked atomic.Bool
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/fileManage/homeList":
			if revoked.Load() {
				fmt.Fprint(w, `{"is_login":true,"code":true,"data":[]}`)
				return
			}
			fmt.Fprint(w, `{"is_login":true,"code":true,"data":[{"name":"影视","path":"/Volume1/电影","f_type":"folder"},{"name":"资料","path":"/Volume2/资料","f_type":"folder"}]}`)
		case "/v2/fileManage/folderInfoAll":
			path := r.URL.Query().Get("path")
			fmt.Fprintf(w, `{"is_login":true,"code":true,"data":{"name":%q,"path":%q,"f_type":"folder"}}`, path[strings.LastIndex(path, "/")+1:], path)
		default:
			http.NotFound(w, r)
		}
	}))
	defer platform.Close()
	a := testApp(t)
	var err error
	a.files, err = nasfiles.NewHandler(nasfiles.Options{AppID: a.config.ID, PlatformURL: platform.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer a.files.Close()
	a.client = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.Query().Get("path") {
		case "/Volume1/电影":
			fmt.Fprint(w, `{"is_login":true,"code":true,"data":{"total":4,"data":[
   {"name":"藏品.MKV","path":"/Volume1/电影/藏品.MKV","size":6200000000,"m_time_stamp":1610000000,"f_type":"file"},
   {"name":"短片.mkv","path":"/Volume1/电影/短片.mkv","size":5000000000,"m_time_stamp":1610000000,"f_type":"file"},
   {"name":"新片.mkv","path":"/Volume1/电影/新片.mkv","size":7300000000,"m_time_stamp":1700000000,"f_type":"file"},
   {"name":"空","path":"/Volume1/电影/空","f_type":"folder"}]}}`)
		case "/Volume1/电影/空":
			fmt.Fprint(w, `{"is_login":true,"code":true,"data":{"total":0,"data":[]}}`)
		case "/Volume2/资料":
			fmt.Fprint(w, `{"is_login":true,"code":true,"data":{"total":1,"data":[
   {"name":"分享.mkv","path":"/Volume2/资料/分享.mkv","size":6900000000,"m_time_stamp":1610000000,"f_type":"file"}]}}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(403)
		}
		return w.Result(), nil
	})}
	call := func(endpoint, body string, code int, other bool, out any) {
		t.Helper()
		r := request("POST", "/v2/proxy/other-app/api/"+endpoint, body)
		if other {
			r.Header.Set("Cookie", "TMSESSNAME=someoneElse; X-Csrf-Token=csrf")
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != code || out != nil && json.Unmarshal(w.Body.Bytes(), out) != nil || code != 200 && strings.Contains(w.Body.String(), "/Volume") {
			t.Fatalf("%s: %d %s", endpoint, w.Code, w.Body.String())
		}
	}
	call("start", `{"paths":["/Volume1/电影2"]}`, 409, false, nil)
	var p progress
	call("start", `{"paths":["/Volume1/电影/空","/Volume2/资料","/Volume1/电影"]}`, 200, false, &p)
	id := fmt.Sprintf(`{"id":%q}`, p.ID)
	call("run", id, 200, false, &p)
	if p.Phase != "done" || p.Dirs != 3 || p.Files != 4 || p.Total != 25_400_000_000 || p.Errors != 0 {
		t.Fatalf("cross-share scan: %+v", p)
	}
	call("view", id, 404, true, nil)
	view := func(q string) result {
		var v result
		call("view", fmt.Sprintf(`{"id":%q,"query":%s}`, p.ID, q), 200, false, &v)
		return v
	}
	v := view(`{"filter":{"folder":"影视","kind":"video","ext":"mkv,mp4","min":5000000000,"before":1700000000}}`)
	if v.Count != 1 || v.Total != 6200000000 || v.Rows[0].Name != "藏品.MKV" {
		t.Fatalf("wrong scoped matches: %+v", v)
	}
	n := v.Rows[0]
	v = view(fmt.Sprintf(`{"dir":%d,"focus":%d,"locate":true,"limit":1}`, n.Parent, n.ID))
	if v.Offset != 1 || v.Rows[0].ID != n.ID || v.Focus == nil || !v.Nodes[1].Focus {
		t.Fatal("locating the file did not synchronize the list and map")
	}
	var tree struct{ Branches []branchPage }
	call("tree", fmt.Sprintf(`{"id":%q,"query":{"dir":%d,"branches":[{"id":0},{"id":%d}]}}`, p.ID, n.Parent, n.Parent), 200, false, &tree)
	if len(tree.Branches) != 2 || len(tree.Branches[0].Rows) != 2 || tree.Branches[0].Rows[1].Size != 6900000000 || tree.Branches[1].Rows[0].Name != "空" {
		t.Fatal("missing sibling branch or empty child")
	}
	if v := view(`{"mode":"empty"}`); v.RowCount != 1 || v.Rows[0].Name != "空" {
		t.Fatal("empty folder ranking incorrect")
	}
	v = view(fmt.Sprintf(`{"exclude":[%d,%d]}`, n.ID, n.ID))
	if v.Total != 19_200_000_000 || v.Count != 3 || v.Status.Total != 25_400_000_000 || v.Stats["ext"][0].Size != v.Total {
		t.Fatal("simulation double-counted selection or altered the scan")
	}
	if v := view(`{}`); v.Total != 25_400_000_000 {
		t.Fatal("simulation leaked into normal view")
	}
	revoked.Store(true)
	call("view", id, 403, false, nil)
	revoked.Store(false)
	call("status", id, 404, false, nil)
}

type pacedSource struct {
	source
	started chan struct{}
}

func (s pacedSource) List(ctx context.Context, p string, emit func([]item) error) error {
	if err := emit([]item{{Name: "first.txt", Size: 42}}); err != nil {
		return err
	}
	close(s.started)
	<-ctx.Done()
	return ctx.Err()
}
func TestPartialResultsAndReplacement(t *testing.T) {
	var reg registry
	roots := []item{{Name: "docs", Path: "/Volume1/docs", Dir: true}}
	p, _ := reg.start("a", roots)
	j, release := reg.acquire(p.ID, "a")
	defer release()
	src := pacedSource{started: make(chan struct{})}
	ctx, _ := j.begin(t.Context(), false)
	done := make(chan struct{})
	go func() { defer close(done); j.run(ctx, src, false) }()
	<-src.started
	v, err := j.view(t.Context(), query{})
	if err != nil || v.Total != 42 || v.Status.Phase != "scanning" {
		t.Fatal("live result missing")
	}
	if _, err := reg.start("a", roots); err != nil {
		t.Fatal(err)
	}
	<-done
	if j.status().Phase != "cancelled" {
		t.Fatal("superseded scan was not cancelled")
	}
	if _, err := j.begin(t.Context(), true); err == nil {
		t.Fatal("retired scan still accepting comparisons")
	}
}
