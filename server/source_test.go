package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
)

type listTransport func(*http.Request) (*http.Response, error)

func (f listTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTOSIncrementalListing(t *testing.T) {
	// Real App Kit checks against a local simulated TOS, separate transport
	// for the streaming list endpoint, which only accepts the fixed TOS URL.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/fileManage/homeList":
			fmt.Fprint(w, `{"is_login":true,"code":true,"data":[{"name":"Movies","path":"/Volume1/videos","f_type":"folder"}]}`)
		case "/v2/fileManage/folderInfoAll":
			switch r.URL.Query().Get("path") {
			case "/Volume1/videos":
				fmt.Fprint(w, `{"is_login":true,"code":true,"data":{"name":"videos","path":"/Volume1/videos","f_type":"folder"}}`)
			case "/Volume1/videos/link":
				fmt.Fprint(w, `{"is_login":true,"code":true,"data":{"name":"link","path":"/Volume1/videos/link","f_type":"folder","f_real_type":"symbolic_link"}}`)
			case "/Volume1/videos/a.mkv":
				fmt.Fprint(w, `{"is_login":true,"code":true,"data":{"name":"a.mkv","path":"/Volume1/videos/a.mkv","f_type":"file","size":6000000000,"m_time_stamp":1710000010}}`)
			default:
				t.Errorf("unverified path reached upstream: %v", r.URL)
				http.Error(w, "", 403)
			}
		default:
			t.Errorf("unexpected upstream request: %v", r.URL)
			http.Error(w, "", 404)
		}
	}))
	defer upstream.Close()
	h, err := nasfiles.NewHandler(nasfiles.Options{AppID: "space-analyzer", PlatformURL: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	const page1 = `{"is_login":true,"code":true,"data":{"total":3,"data":[{"name":"a.mkv","path":"/Volume1/videos/a.mkv","f_type":"file","size":"6000000000","m_time_stamp":1710000000},{"name":"link","path":"/Volume1/videos/link","f_type":"app_link"}]}}`
	const page2 = `{"is_login":true,"code":true,"data":{"total":3,"data":[{"name":"archive","path":"/Volume1/videos/archive","f_type":"folder"}]}}`
	for _, tc := range []struct {
		name    string
		second  string
		wantErr string
	}{
		{"complete", page2, ""},
		{"cancel", "", "cancelled"},
		{"repeated name", `{"is_login":true,"code":true,"data":{"total":3,"data":[{"name":"a.mkv","path":"/Volume1/videos/a.mkv","f_type":"file","size":6000000000}]}}`, "FILE_DIRECTORY_CHANGED"},
		{"invalid child", `{"is_login":true,"code":true,"data":{"total":3,"data":[{"name":"other","path":"/Volume1/other","f_type":"folder"}]}}`, "FILE_UPSTREAM_INVALID"},
		{"revoked", `{"is_login":false,"code":false,"code_num":117,"data":[]}`, "TOS_SESSION_EXPIRED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var batches [][]item
			pages := 0
			client := &http.Client{Transport: listTransport(func(r *http.Request) (*http.Response, error) {
				pages++
				q := r.URL.Query()
				if r.URL.Host != "127.0.0.1:8181" || r.URL.Path != "/v2/fileManage/list" || q.Get("path") != "/Volume1/videos" || r.Header.Get("X-Csrf-Token") != "x" || r.Header.Get("Cookie") != "TMSESSNAME=test; X-Csrf-Token=x; userName=user" {
					t.Fatal("expected only the active user's TOS credentials at the fixed list endpoint")
				}
				rec := httptest.NewRecorder()
				switch q.Get("page") {
				case "1":
					fmt.Fprint(rec, page1)
				case "2":
					if len(batches) != 1 || tc.second == "" {
						t.Fatal("requested another page before emitting the first, or after cancellation")
					}
					fmt.Fprint(rec, tc.second)
				default:
					t.Fatalf("unexpected page %s", q.Get("page"))
				}
				return rec.Result(), nil
			})}
			a := &application{files: h, client: client}
			r := httptest.NewRequest("POST", "http://nas:8181/api/scan", nil)
			r.Header.Set("Cookie", "TMSESSNAME=test; X-Csrf-Token=x; userName=user; unrelated=private")
			r.Header.Set("X-Csrf-Token", "x")
			src := a.source(r)
			roots, err := src.Roots(ctx)
			if err != nil || len(roots) != 1 || roots[0].Name != "Movies" {
				t.Fatalf("roots: %+v, %v", roots, err)
			}
			emit := func(batch []item) error {
				batches = append(batches, batch)
				if tc.second == "" {
					cancel()
				}
				return nil
			}
			if err := src.List(ctx, "/Volume1/videos/link/private", emit); err == nil || pages != 0 {
				t.Fatal("scanned through a link")
			}
			err = src.List(ctx, roots[0].Path, emit)
			want := item{Name: "a.mkv", Path: "/Volume1/videos/a.mkv", Size: 6000000000, Modified: 1710000000}
			if len(batches) < 1 || len(batches[0]) != 1 || batches[0][0] != want {
				t.Fatalf("unexpected first page: %+v", batches)
			}
			switch tc.wantErr {
			case "":
				if err != nil || len(batches) != 2 || len(batches[1]) != 1 || !batches[1][0].Dir || batches[1][0].Name != "archive" {
					t.Fatalf("second page: %+v %v", batches, err)
				}
				if _, err = src.Open(ctx, want); !errors.Is(err, nasfiles.ErrFileChanged) {
					t.Fatalf("accepted a file modified since the scan: %v", err)
				}
			case "cancelled":
				if !errors.Is(err, context.Canceled) || pages != 1 {
					t.Fatalf("cancel: %v (%d pages)", err, pages)
				}
			default:
				var api *apiError
				if !errors.As(err, &api) || api.code != tc.wantErr || len(batches) != 1 {
					t.Fatalf("bad page reached scan: %+v, %v", batches, err)
				}
			}
		})
	}
}

func TestLocalSourceRefusesReplacedDirectory(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	outside := t.TempDir()
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{sub, outside} {
		if err := os.WriteFile(filepath.Join(dir, "file"), []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := localSource(root)
	var batch []item
	emit := func(items []item) error { batch = append(batch, items...); return nil }
	if err := src.List(ctx, sub, emit); err != nil || len(batch) != 1 {
		t.Fatalf("list: %+v %v", batch, err)
	}
	f, err := src.Open(ctx, batch[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sub, sub+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, sub); err != nil {
		t.Fatal(err)
	}
	if err := f.Verify(); err == nil {
		t.Fatal("file accepted after replacement of its parent")
	}
	if _, err := src.Open(ctx, batch[0]); err == nil {
		t.Fatal("opened file outside the development root")
	}
	for _, p := range []string{sub, outside, root + "/../"} {
		if err := src.List(ctx, p, emit); err == nil {
			t.Fatalf("followed path outside root: %s", p)
		}
	}
}
