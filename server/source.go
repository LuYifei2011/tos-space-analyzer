package main

import (
	"context"
	"encoding/json"
	"hash/maphash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
	"golang.org/x/sys/unix"
)

type item struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"` // Unix seconds; 0 when unavailable
}

type verifiedFile interface {
	io.Reader
	io.ReaderAt
	io.Closer
	Verify() error
}

// A source belongs to a single operation. Never save it in the result index.
// List can deliver pages before a failure; only nil means a complete directory.
type source interface {
	Roots(context.Context) ([]item, error)
	List(context.Context, string, func([]item) error) error
	Open(context.Context, item) (verifiedFile, error)
}

func (a *application) source(r *http.Request) source {
	if a.dev {
		return localSource(a.devRoot)
	}
	// Hold neither the incoming body nor the server request context while a
	// scan is in progress. Bind platform calls to the operation context.
	auth := &http.Request{Host: r.Host, Header: make(http.Header)}
	for _, key := range []string{"Origin", "Sec-Fetch-Site", "X-Csrf-Token"} {
		for _, v := range r.Header.Values(key) {
			auth.Header.Add(key, v)
		}
	}
	for _, key := range []string{"TMSESSNAME", "X-Csrf-Token", "userName"} {
		for _, c := range r.CookiesNamed(key) {
			auth.AddCookie(c)
		}
	}
	return &tosSource{auth, a.files, a.client}
}

type tosSource struct {
	auth   *http.Request
	files  *nasfiles.Handler
	client *http.Client
}

func fileServiceError(err error) error {
	status, code := nasfiles.ErrorInfo(err)
	return &apiError{status, code}
}

func (s *tosSource) Roots(ctx context.Context) ([]item, error) {
	roots, err := s.files.List(s.auth.WithContext(ctx), "")
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fileServiceError(err)
	}
	items := make([]item, 0, len(roots.Entries))
	for _, e := range roots.Entries {
		items = append(items, item{Name: e.Name, Path: e.Path, Dir: true})
	}
	return items, nil
}

func (s *tosSource) Open(ctx context.Context, entry item) (verifiedFile, error) {
	file, err := s.files.Open(s.auth.WithContext(ctx), entry.Path)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fileServiceError(err)
	}
	mtime, _ := time.Parse(time.RFC3339, file.Entry().ModifiedAt)
	if entry.Dir || file.Size() != entry.Size || (entry.Modified != 0 && (mtime.IsZero() || mtime.Unix() != entry.Modified)) {
		file.Close()
		return nil, nasfiles.ErrFileChanged
	}
	return file, nil
}

// App Kit v0.4's List buffers and sorts the whole directory, up to 100,000
// entries. Use its Stat for the share and complete ancestor checks, then read
// /list incrementally with the same credentials. Each page is authorized by TOS.
func (s *tosSource) List(ctx context.Context, dir string, emit func([]item) error) error {
	e, err := s.files.Stat(s.auth.WithContext(ctx), dir)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fileServiceError(err)
	}
	if e.Kind != "directory" {
		return &apiError{409, "FILE_NOT_DIRECTORY"}
	}
	credentials, err := tosapp.ReadCredentials(s.auth)
	if err != nil {
		return err
	}
	seed := maphash.MakeSeed()
	// Keep short fingerprints instead of all paths for multi-page duplicate
	// detection. A collision fails the listing as changed, never double-counts.
	seen := make(map[uint64]struct{})
	total, consumed := -1, 0
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := s.page(ctx, credentials, dir, page)
		if err != nil {
			return err
		}
		if total < 0 {
			total = *data.Total
			// Include skipped system entries in the bound on per-directory fingerprints.
			if total > 2600000 {
				return &apiError{409, "FILE_TOO_MANY_ENTRIES"}
			}
		}
		n := len(data.Entries)
		if *data.Total != total || n > total-consumed || (n == 0 && consumed < total) {
			return &apiError{409, "FILE_DIRECTORY_CHANGED"}
		}
		batch := make([]item, 0, n)
		for _, row := range data.Entries {
			if row.Name == "" || row.Name == "." || row.Name == ".." || strings.ContainsAny(row.Name, "/\\") || row.Path != dir+"/"+row.Name {
				return &apiError{502, "FILE_UPSTREAM_INVALID"}
			}
			key := maphash.String(seed, row.Name)
			if _, exists := seen[key]; exists {
				return &apiError{409, "FILE_DIRECTORY_CHANGED"}
			}
			seen[key] = struct{}{}
			if strings.Contains(strings.ToLower(row.Kind+" "+row.RealKind), "link") || !visibleName(row.Name) || len(row.Path) > 4096 {
				continue
			}
			child := item{Path: row.Path, Name: row.Name, Dir: row.Kind == "folder"}
			if !child.Dir {
				child.Size, err = row.Size.Int64()
				if err != nil || row.Kind == "" || child.Size < 0 || child.Size > 1<<53-1 {
					return &apiError{502, "FILE_UPSTREAM_INVALID"}
				}
			}
			if row.Modified != "" {
				child.Modified, err = row.Modified.Int64()
				if err != nil || child.Modified < 0 || child.Modified > 253402300799 {
					return &apiError{502, "FILE_UPSTREAM_INVALID"}
				}
			}
			batch = append(batch, child)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(batch) > 0 {
			if err := emit(batch); err != nil {
				return err
			}
		}
		consumed += n
		if consumed == total {
			return ctx.Err()
		}
	}
}

func visibleName(name string) bool {
	return utf8.ValidString(name) && !strings.HasPrefix(name, "@") && !strings.EqualFold(name, "#recycle") && !strings.ContainsRune(name, '\\') && !strings.ContainsFunc(name, unicode.IsControl)
}

const sourcePageSize = 1000

type tosPage struct {
	Total   *int `json:"total"`
	Entries []struct {
		Name     string      `json:"name"`
		Path     string      `json:"path"`
		Kind     string      `json:"f_type"`
		RealKind string      `json:"f_real_type"`
		Size     json.Number `json:"size"`
		Modified json.Number `json:"m_time_stamp"`
	} `json:"data"`
}

func (s *tosSource) page(ctx context.Context, credentials tosapp.Credentials, dir string, page int) (*tosPage, error) {
	query := url.Values{"path": {dir}, "limit": {strconv.Itoa(sourcePageSize)}, "page": {strconv.Itoa(page)}, "order": {"false"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8181/v2/fileManage/list?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if err := credentials.Apply(req.Header); err != nil {
		return nil, err
	}
	if c, err := s.auth.Cookie("userName"); err == nil {
		req.AddCookie(c)
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &apiError{503, "FILE_UPSTREAM_UNAVAILABLE"}
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401:
		return nil, &apiError{401, "TOS_SESSION_EXPIRED"}
	case 403:
		return nil, &apiError{409, "FILE_ACCESS_DENIED"}
	case 200:
	default:
		return nil, &apiError{503, "FILE_UPSTREAM_UNAVAILABLE"}
	}

	var envelope struct {
		Login  *bool           `json:"is_login"`
		Code   *bool           `json:"code"`
		Number int             `json:"code_num"`
		Data   json.RawMessage `json:"data"`
	}
	const maxBytes = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(raw) > maxBytes || !utf8.Valid(raw) || json.Unmarshal(raw, &envelope) != nil || envelope.Login == nil || envelope.Code == nil {
		return nil, &apiError{502, "FILE_UPSTREAM_INVALID"}
	}
	if !*envelope.Login || envelope.Number == 24 || envelope.Number == 27 || envelope.Number == 117 {
		return nil, &apiError{401, "TOS_SESSION_EXPIRED"}
	}
	if !*envelope.Code {
		return nil, &apiError{409, "FILE_ACCESS_DENIED"}
	}
	p := new(tosPage)
	if envelope.Number != 0 || json.Unmarshal(envelope.Data, p) != nil || p.Total == nil || *p.Total < 0 || p.Entries == nil || len(p.Entries) > sourcePageSize {
		return nil, &apiError{502, "FILE_UPSTREAM_INVALID"}
	}
	return p, nil
}

type localSource string

func (root localSource) Roots(ctx context.Context) ([]item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if root == "" {
		return []item{}, nil
	}
	return []item{{Name: path.Base(string(root)), Path: string(root), Dir: true}}, nil
}

// Walk from the filesystem root by descriptor. A directory replaced by a
// symlink during the scan cannot redirect a later open outside the test root.
func (root localSource) open(name string, directory bool) (*os.File, error) {
	if root == "" || root == "/" || !path.IsAbs(name) || path.Clean(name) != name || !utf8.ValidString(name) || (name != string(root) && !strings.HasPrefix(name, string(root)+"/")) {
		return nil, &apiError{409, "FILE_ACCESS_DENIED"}
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(name[1:], "/")
	for i, part := range parts {
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
		if i+1 < len(parts) || directory {
			flags |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, &apiError{409, "FILE_ACCESS_DENIED"}
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (root localSource) List(ctx context.Context, dir string, emit func([]item) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := root.open(dir, true)
	if err != nil {
		return err
	}
	defer f.Close()
	fd := int(f.Fd())
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := f.Readdirnames(sourcePageSize)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &apiError{409, "FILE_READ_FAILED"}
		}
		batch := make([]item, 0, len(names))
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !visibleName(name) {
				continue
			}
			var st unix.Stat_t
			if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return &apiError{409, "FILE_DIRECTORY_CHANGED"}
			}
			kind := st.Mode & unix.S_IFMT
			if kind != unix.S_IFREG && kind != unix.S_IFDIR {
				continue
			}
			child := item{Name: name, Path: dir + "/" + name, Dir: kind == unix.S_IFDIR, Modified: st.Mtim.Sec}
			if !child.Dir {
				child.Size = st.Size
			}
			batch = append(batch, child)
		}
		if len(batch) > 0 {
			if err := emit(batch); err != nil {
				return err
			}
		}
	}
}

func (root localSource) Open(ctx context.Context, entry item) (verifiedFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := root.open(entry.Path, false)
	if err != nil {
		return nil, err
	}
	before, err := f.Stat()
	if err != nil || entry.Dir || !before.Mode().IsRegular() || before.Size() != entry.Size || (entry.Modified != 0 && entry.Modified != before.ModTime().Unix()) {
		f.Close()
		return nil, nasfiles.ErrFileChanged
	}
	return &localFile{f, root, before, ctx}, nil
}

type localFile struct {
	*os.File
	root   localSource
	before os.FileInfo
	ctx    context.Context
}

func (f *localFile) Verify() error {
	if err := f.ctx.Err(); err != nil {
		return err
	}
	opened, err := f.root.open(f.Name(), false)
	if err != nil {
		return err
	}
	defer opened.Close()
	now, err := opened.Stat()
	if err != nil || !os.SameFile(now, f.before) || now.Size() != f.before.Size() || !now.ModTime().Equal(f.before.ModTime()) {
		return nasfiles.ErrFileChanged
	}
	return nil
}
