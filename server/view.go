package main

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"strings"
	"time"
)

type filter struct {
	Folder string `json:"folder"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Ext    string `json:"ext"`
	Min    *int64 `json:"min"`
	Max    *int64 `json:"max"`
	Before *int64 `json:"before"`
	After  *int64 `json:"after"`
}
type branchRequest struct {
	ID     int `json:"id"`
	Offset int `json:"offset"`
}
type branchPage struct {
	branchRequest
	Count int    `json:"count"`
	Rows  []node `json:"rows"`
}
type query struct {
	Exclude    []int           `json:"exclude"`
	Branches   []branchRequest `json:"branches"`
	Dir        int             `json:"dir"`
	Focus      int             `json:"focus"`
	Offset     int             `json:"offset"`
	TreeOffset int             `json:"treeOffset"`
	Limit      int             `json:"limit"`
	Mode       string          `json:"mode"`
	Filter     filter          `json:"filter"`
	Locate     bool            `json:"locate"`
}
type bucket struct {
	Key   string `json:"key"`
	Size  int64  `json:"size"`
	Count int    `json:"count"`
}

func (b *bucket) add(size int64) { b.Count++; b.Size += size }

type node struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Dir      bool   `json:"dir"`
	Parent   int    `json:"parent"`
	Kind     string `json:"kind"`
	Count    int    `json:"count"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified,omitempty"`
	Group    int32  `json:"group,omitempty"`
	Focus    bool   `json:"focus,omitempty"`
	More     bool   `json:"more,omitempty"`
	Children []node `json:"children,omitempty"`
}
type result struct {
	Status    progress            `json:"status"`
	Trail     []node              `json:"trail"`
	Tree      []node              `json:"tree"`
	TreeCount int                 `json:"treeCount"`
	Nodes     []node              `json:"nodes"`
	Rows      []node              `json:"rows"`
	Total     int64               `json:"total"`
	Count     int                 `json:"count"`
	RowCount  int                 `json:"rowCount"`
	Offset    int                 `json:"offset"`
	Stats     map[string][]bucket `json:"stats"`
	Focus     *node               `json:"focus,omitempty"`
}

var kinds = []string{"video", "photo", "audio", "archive", "document", "disk", "code", "other"}
var kindByExt = func() map[string]int {
	extensions := []string{
		"mp4 mkv avi m4v mov wmv flv ts mpg mpeg webm mts m2ts 3gp rmvb vob",
		"jpg jpeg png heic gif tif tiff bmp webp cr2 nef arw psd avif dng raf raw svg heif",
		"mp3 flac wav m4a aac ape ogg opus alac wma aiff",
		"zip 7z rar gz xz tar tgz bz2 zst lz4 cab deb apk",
		"pdf doc docx xls xlsx ppt pptx csv txt md epub mobi pages numbers key rtf odt",
		"iso img dmg vhd vhdx vmdk qcow qcow2 bin",
		"js jsx tsx py go rs c cpp h java vue html css json yml yaml xml sh sql php rb swift kt",
	}
	out := map[string]int{}
	for k, s := range extensions {
		for _, ext := range strings.Fields(s) {
			out[ext] = k
		}
	}
	return out
}()

type subtotal struct {
	size, largest   int64
	count, kind     int
	inside, matched bool
	first           int32 // linked list of matching files, in decreasing size order
	children        []int32
}
type analysis struct {
	exclude []int
	index
	filter                            filter
	root                              int
	dirsums                           []subtotal
	next                              []int32
	extKinds                          []int
	files, folders, empty, duplicates []int32
	groups                            []int32
	stats                             map[string][]bucket
}

func (a *analysis) node(id int) node {
	if id >= 0 {
		d, v := a.dirs[id], a.dirsums[id]
		return node{ID: id, Name: d.name, Path: d.path, Dir: true, Kind: kinds[v.kind], Parent: d.parent, Count: v.count, Size: v.size}
	}
	f := a.file(id)
	n := node{ID: id, Name: f.name, Path: a.dirs[f.parent].path + "/" + f.name, Parent: int(f.parent), Size: f.size, Modified: f.modified, Count: 1, Kind: kinds[a.extKinds[f.ext]]}
	if a.groups != nil {
		n.Group = a.groups[-id-1]
	}
	return n
}
func buckets(names ...string) []bucket {
	out := make([]bucket, len(names))
	for i, key := range names {
		out[i].Key = key
	}
	return out
}
func (a *analysis) build(ctx context.Context) error {
	q := a.filter
	a.dirsums = make([]subtotal, len(a.dirs))
	folder := strings.ToLower(strings.Trim(q.Folder, "/"))
	for i, d := range a.dirs {
		v := &a.dirsums[i]
		v.inside = i == a.root || a.dirsums[d.parent].inside
		v.matched = folder == "" || a.dirsums[d.parent].matched || strings.EqualFold(d.name, folder) || strings.Contains(strings.ToLower(d.path)+"/", "/"+folder+"/")
		v.kind = len(kinds) - 1
	}
	byType := buckets(kinds...)
	ext := buckets(a.exts...)
	byAge := buckets("day", "week", "month", "year", "twoYears", "older", "unknown")
	bySize := buckets("tiny", "small", "medium", "large", "huge")
	now := time.Now()
	ages := []int64{now.Add(-24 * time.Hour).Unix(), now.AddDate(0, 0, -7).Unix(), now.AddDate(0, -1, 0).Unix(), now.AddDate(-1, 0, 0).Unix(), now.AddDate(-2, 0, 0).Unix()}
	allowed := make([]bool, len(ext))
	a.extKinds = make([]int, len(ext))
	acceptable := map[string]bool{}
	for _, key := range strings.Split(strings.ToLower(q.Ext), ",") {
		acceptable[strings.TrimPrefix(strings.TrimSpace(key), ".")] = true
	}
	for i, key := range a.exts {
		k, ok := kindByExt[key]
		if !ok {
			k = len(kinds) - 1
		}
		a.extKinds[i] = k
		allowed[i] = (q.Kind == "" || q.Kind == kinds[k]) && (q.Ext == "" || acceptable[key])
	}
	name := strings.ToLower(q.Name)
	a.files = make([]int32, 0, a.counts.Files)
	// A sparse removal list is expanded to a bitset only for a simulated view.
	var omitted []uint64
	if len(a.exclude) > 0 {
		omitted = make([]uint64, (a.counts.Files+63)/64)
		for _, id := range a.exclude {
			if id >= 0 || id < -a.counts.Files {
				return &apiError{400, "INVALID_QUERY"}
			}
			i := -id - 1
			omitted[i/64] |= 1 << (i % 64)
		}
	}
	for i := 1; i <= a.counts.Files; i++ {
		if i%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if len(omitted) > 0 && omitted[(i-1)/64]&(1<<((i-1)%64)) != 0 {
			continue
		}
		f := a.file(-i)
		d := &a.dirsums[f.parent]
		if !d.matched || !allowed[f.ext] || q.Min != nil && f.size <= *q.Min || q.Max != nil && f.size >= *q.Max ||
			q.Before != nil && (f.modified == 0 || f.modified >= *q.Before) || q.After != nil && (f.modified == 0 || f.modified <= *q.After) ||
			name != "" && !strings.Contains(strings.ToLower(f.name), name) {
			continue
		}
		k := a.extKinds[f.ext]
		d.size += f.size
		d.count++
		if f.size > d.largest {
			d.largest = f.size
			d.kind = k
		}
		if !d.inside {
			continue
		}
		a.files = append(a.files, int32(-i))
		if a.groups != nil && a.groups[i-1] != 0 {
			a.duplicates = append(a.duplicates, int32(-i))
		}
		byType[k].add(f.size)
		ext[f.ext].add(f.size)
		age := 0
		for age < len(ages) && f.modified < ages[age] {
			age++
		}
		if f.modified == 0 {
			age = 6
		}
		byAge[age].add(f.size)
		size := 0
		for _, threshold := range []int64{1e6, 1e8, 1e9, 5e9} {
			if f.size < threshold {
				break
			}
			size++
		}
		bySize[size].add(f.size)
	}
	for i := len(a.dirs) - 1; i > 0; i-- {
		d, v := a.dirs[i], a.dirsums[i]

		parent := &a.dirsums[d.parent]
		parent.count += v.count
		parent.size += v.size
		if v.largest > parent.largest {
			parent.largest = v.largest
			parent.kind = v.kind
		}
		if v.count > 0 || q == (filter{}) || (v.matched && q == (filter{Folder: q.Folder})) {
			a.folders = append(a.folders, int32(i))
			if v.inside && i != a.root && d.complete && !d.nonempty {
				a.empty = append(a.empty, int32(i))
			}
		}
	}
	// Sorted IDs are shared by page requests, charts and the directory tree.
	slices.SortFunc(a.folders, func(x, y int32) int {
		return cmp.Or(cmp.Compare(a.dirsums[y].size, a.dirsums[x].size), strings.Compare(a.dirs[x].name, a.dirs[y].name))
	})
	for _, i := range a.folders {
		p := &a.dirsums[a.dirs[i].parent]
		p.children = append(p.children, i)
	}
	// Keep sibling branches visible even when the chart drills down.
	a.folders = slices.DeleteFunc(a.folders, func(i int32) bool { return int(i) == a.root || !a.dirsums[i].inside })
	slices.SortFunc(a.empty, func(x, y int32) int { return strings.Compare(a.dirs[x].path, a.dirs[y].path) })
	slices.SortFunc(a.duplicates, func(x, y int32) int { return cmp.Compare(a.groups[-x-1], a.groups[-y-1]) })
	a.next = make([]int32, a.counts.Files)
	if len(a.files) > 4096 {
		a.files = a.index.sortBySize(ctx, a.files, a.next, a.dirsums[a.root].largest)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	} else {
		slices.SortFunc(a.files, func(x, y int32) int {
			return cmp.Or(cmp.Compare(a.file(int(y)).size, a.file(int(x)).size), cmp.Compare(y, x))
		})
	}
	for i := len(a.files) - 1; i >= 0; i-- {
		id := a.files[i]
		v := &a.dirsums[a.file(int(id)).parent]
		a.next[-id-1] = v.first
		v.first = id
	}
	a.stats = map[string][]bucket{"kind": byType, "age": byAge, "size": bySize, "ext": ext}
	for name, items := range a.stats {
		items = slices.DeleteFunc(items, func(b bucket) bool { return b.Count == 0 })
		if name == "ext" || name == "kind" {
			slices.SortFunc(items, func(x, y bucket) int {
				return cmp.Or(cmp.Compare(y.Size, x.Size), cmp.Compare(y.Count, x.Count), strings.Compare(x.Key, y.Key))
			})
		}
		if len(items) > 100 {
			remainder := bucket{Key: "…"}
			for _, v := range items[100:] {
				remainder.Count += v.Count
				remainder.Size += v.Size
			}
			items = append(slices.Clone(items[:100]), remainder)
		}
		a.stats[name] = items
	}
	return ctx.Err()
}

// Split a bounded layout budget proportionally. Keep the selected item even
// if it falls outside the first page, and aggregate the tail without loss.
func (a *analysis) chart(parent, depth, budget int, focus map[int]int) []node {
	d := a.dirsums[parent]
	out := []node{}
	if d.size == 0 && focus[parent] < 0 {
		n := a.node(focus[parent])
		n.Focus = true
		return []node{n}
	}
	if d.size == 0 || depth == 0 || budget < 2 {
		return out
	}
	limit := min(96, max(1, budget/3))
	children := d.children
	file := d.first
	left, count := d.size, d.count
	pin := focus[parent]
	add := func(id int) {
		n := a.node(id)
		n.Focus = pin == id
		out = append(out, n)
		left -= n.Size
		count -= n.Count
	}
	if pin != 0 {
		add(pin)
	}
	for len(out) < limit && left > 0 && (len(children) > 0 || file != 0) {
		var id int
		if file != 0 && (len(children) == 0 || a.file(int(file)).size > a.dirsums[children[0]].size) {
			id = int(file)
			file = a.next[-file-1]
		} else {
			id = int(children[0])
			children = children[1:]
		}
		if id != pin {
			add(id)
		}
	}
	if pin != 0 {
		slices.SortFunc(out, func(x, y node) int { return cmp.Compare(y.Size, x.Size) })
	}
	if left > 0 {
		out = append(out, node{ID: 0, Kind: "other", Parent: parent, Size: left, Count: count, More: true})
	}
	for i, n := range out {
		if n.Dir && n.Size > 0 {
			sub := int(float64(budget-len(out)) * float64(n.Size) / float64(d.size))
			out[i].Children = a.chart(n.ID, depth-1, sub, focus)
		}
	}
	return out
}

func (j *job) analyze(ctx context.Context, q query) (*analysis, progress, error) {
	j.viewMu.Lock()
	defer j.viewMu.Unlock()
	j.mu.Lock()
	st := j.statusLocked()
	if len(q.Exclude) > 10000 || q.Dir < 0 || q.Dir >= len(j.dirs) || q.Focus > 0 || q.Focus < -st.Files || q.Offset < 0 || q.TreeOffset < 0 {
		j.mu.Unlock()
		return nil, st, &apiError{400, "INVALID_QUERY"}
	}
	a := j.cache
	fresh := a == nil || a.root != q.Dir || !reflect.DeepEqual(a.filter, q.Filter) ||
		!slices.Equal(q.Exclude, a.exclude) || a.counts.Files != st.Files || a.counts.Dirs != st.Dirs ||
		a.counts.Scanned != st.Scanned || len(a.groups) != len(j.groups) ||
		len(j.groups) > 0 && &a.groups[0] != &j.groups[0]
	if fresh {
		a = &analysis{
			index:  index{dirs: slices.Clone(j.dirs), blocks: slices.Clone(j.blocks), exts: slices.Clone(j.exts), counts: st},
			filter: q.Filter, root: q.Dir, groups: j.groups, exclude: slices.Clone(q.Exclude),
		}
	}
	j.mu.Unlock()
	if fresh {
		if err := a.build(ctx); err != nil {
			return nil, st, err
		}
		j.cache = a
	}
	return a, st, nil
}
func (j *job) tree(ctx context.Context, q query) ([]branchPage, error) {
	if len(q.Branches) > 20 {
		return nil, &apiError{400, "INVALID_QUERY"}
	}
	a, _, err := j.analyze(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]branchPage, 0, len(q.Branches))
	for _, b := range q.Branches {
		if b.ID < 0 || b.ID >= len(a.dirs) || b.Offset < 0 {
			return nil, &apiError{400, "INVALID_QUERY"}
		}
		ids := a.dirsums[b.ID].children
		b.Offset = min(b.Offset, len(ids))
		page := branchPage{branchRequest: b, Count: len(ids), Rows: []node{}}
		for _, id := range ids[b.Offset:min(b.Offset+40, len(ids))] {
			page.Rows = append(page.Rows, a.node(int(id)))
		}
		out = append(out, page)
	}
	return out, nil
}
func (j *job) view(ctx context.Context, q query) (result, error) {
	a, st, err := j.analyze(ctx, q)
	if err != nil {
		return result{}, err
	}
	d := a.dirsums[q.Dir]
	res := result{Status: st, Total: d.size, Count: d.count, Stats: a.stats, TreeCount: len(d.children), Tree: []node{}, Rows: []node{}}
	for i := q.Dir; i > 0; i = a.dirs[i].parent {
		res.Trail = append(res.Trail, a.node(i))
	}
	slices.Reverse(res.Trail)
	if res.Trail == nil {
		res.Trail = []node{}
	}
	for i := q.TreeOffset; i < len(d.children) && len(res.Tree) < 80; i++ {
		res.Tree = append(res.Tree, a.node(int(d.children[i])))
	}
	rows := a.files
	switch q.Mode {
	case "folders":
		rows = a.folders
	case "empty":
		rows = a.empty
	case "duplicates":
		rows = a.duplicates
	}
	res.RowCount = len(rows)
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 80
	}
	focus := map[int]int{}
	if q.Focus < 0 && slices.Contains(a.files, int32(q.Focus)) {
		n := a.node(q.Focus)
		res.Focus = &n
		focus[n.Parent] = n.ID
		for i := n.Parent; i != q.Dir && i > 0; i = a.dirs[i].parent {
			focus[a.dirs[i].parent] = i
		}
		if q.Locate {
			if pos := slices.Index(rows, int32(n.ID)); pos >= 0 {
				q.Offset = pos / limit * limit
			}
		}
	}
	res.Offset = min(q.Offset, len(rows))
	for i := res.Offset; i < len(rows) && len(res.Rows) < limit; i++ {
		res.Rows = append(res.Rows, a.node(int(rows[i])))
	}
	res.Nodes = a.chart(q.Dir, 4, 800, focus)
	return res, nil
}
