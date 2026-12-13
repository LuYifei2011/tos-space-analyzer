package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type progress struct {
	ID         string   `json:"id"`
	Phase      string   `json:"phase"`
	Files      int      `json:"files"`
	Dirs       int      `json:"dirs"`
	Total      int64    `json:"total"`
	Scanned    int      `json:"scanned"`
	Errors     int      `json:"errors"`
	Skipped    []string `json:"skipped"`
	Groups     int      `json:"groups"`
	Redundant  int64    `json:"redundant"`
	Compared   int      `json:"compared"`
	Candidates int      `json:"candidates"`
	Elapsed    int64    `json:"elapsed"`
	Current    string   `json:"current"`
	Reason     string   `json:"reason"`
}

// Names are stored once. A negative file ID addresses an immutable record. Positive
// IDs point into a parent-before-child directory table. 0 is the virtual root.
type record struct {
	name           string
	size, modified int64
	parent, ext    int32
}
type directory struct {
	name, path         string
	parent             int
	complete, nonempty bool
}

const blockSize = 8192

type block [blockSize]record
type index struct {
	dirs   []directory
	blocks []*block
	exts   []string
	counts progress
}

func (s *index) file(id int) *record { i := -id - 1; return &s.blocks[i/blockSize][i%blockSize] }
func (s *index) entry(id int) item {
	f := s.file(id)
	return item{Name: f.name, Path: s.dirs[f.parent].path + "/" + f.name, Size: f.size, Modified: f.modified}
}

type job struct {
	mu sync.Mutex
	index
	retired     bool
	roots       []string
	scanErrors  int
	scanSkipped []string
	extIDs      map[string]int32
	started     time.Time
	cancel      context.CancelFunc
	spent       int64
	budget      *atomic.Int64
	groups      []int32
	viewMu      sync.Mutex
	cache       *analysis
}

func newJob(roots []item, budget *atomic.Int64) *job {
	var token [16]byte
	rand.Read(token[:])
	j := &job{budget: budget, extIDs: map[string]int32{}}
	j.counts = progress{ID: hex.EncodeToString(token[:]), Phase: "ready", Skipped: []string{}}
	j.dirs = []directory{{}}
	for _, r := range roots {
		j.roots = append(j.roots, r.Path)
		j.dirs = append(j.dirs, directory{name: r.Name, path: r.Path})
	}
	j.counts.Dirs = len(roots)
	return j
}
func (j *job) statusLocked() progress {
	p := j.counts
	if j.cancel != nil {
		p.Elapsed = time.Since(j.started).Milliseconds()
	}
	p.Skipped = slices.Clone(p.Skipped)
	return p
}
func (j *job) status() progress { j.mu.Lock(); defer j.mu.Unlock(); return j.statusLocked() }
func (j *job) stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		j.cancel()
	} else if j.counts.Phase == "ready" {
		j.counts.Phase = "cancelled"
	}
}
func (j *job) skip(name string) {
	j.counts.Errors++
	if len(j.counts.Skipped) < 30 {
		j.counts.Skipped = append(j.counts.Skipped, name)
	}
}

var limitReached = errors.New("index budget exhausted")

func (j *job) appendPage(parent int, items []item) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, v := range items {
		// Account for index, names, auxiliary query arrays, directory aggregation
		// and extension dictionaries before retaining another record.
		charge := int64(80 + len(v.Name))
		if v.Dir {
			charge += int64(360 + len(v.Path))
		}
		ext := ""
		if !v.Dir {
			ext = strings.ToLower(strings.TrimPrefix(path.Ext(v.Name), "."))
			if _, ok := j.extIDs[ext]; !ok {
				charge += 256 + int64(len(ext))
			}
		}
		if v.Size < 0 || v.Size > 1<<63-1-j.counts.Total {
			return limitReached
		}
		if j.budget.Add(charge) > 195<<20 {
			j.budget.Add(-charge)
			return limitReached
		}
		j.spent += charge
		j.dirs[parent].nonempty = true
		if v.Dir {
			j.dirs = append(j.dirs, directory{path: v.Path, name: v.Name, parent: parent})
			j.counts.Dirs++
			continue
		}
		e, ok := j.extIDs[ext]
		if !ok {
			e = int32(len(j.exts))
			j.extIDs[ext] = e
			j.exts = append(j.exts, ext)
		}
		i := j.counts.Files
		if i%blockSize == 0 {
			j.blocks = append(j.blocks, new(block))
		}
		*j.file(-i - 1) = record{v.Name, v.Size, v.Modified, int32(parent), e}
		j.counts.Total += v.Size
		j.counts.Files++
	}
	return nil
}
func (j *job) scan(ctx context.Context, src source) {
	// A single growing BFS queue doubles as the directory index. Use waves
	// of workers so no worker blocks enqueuing a directory into its own queue.
	next := 1
	for ctx.Err() == nil {
		j.mu.Lock()
		end := len(j.dirs)
		j.mu.Unlock()
		if next >= end {
			return
		}
		var wg sync.WaitGroup
		for range min(4, end-next) {
			wg.Go(func() {
				for ctx.Err() == nil {
					j.mu.Lock()
					if next >= end {
						j.mu.Unlock()
						return
					}
					id := next
					next++
					name := j.dirs[id].path
					j.counts.Current = name
					j.mu.Unlock()
					err := src.List(ctx, name, func(batch []item) error {
						if err := ctx.Err(); err != nil {
							return err
						}
						return j.appendPage(id, batch)
					})
					j.mu.Lock()
					var failure *apiError
					switch {
					case err == nil:
						j.dirs[id].complete = true
						j.counts.Scanned++
					case ctx.Err() != nil:
					case errors.Is(err, limitReached):
						j.counts.Reason = "LIMIT"
						j.cancel()
					case errors.As(err, &failure) && failure.status == 401:
						j.counts.Reason = "SESSION"
						j.cancel()
					default:
						j.skip(name)
					}
					j.mu.Unlock()
				}
			})
		}
		wg.Wait()
	}
}
func (j *job) begin(parent context.Context, duplicate bool) (context.Context, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.retired || j.cancel != nil || (!duplicate && j.counts.Phase != "ready") || (duplicate && (j.counts.Phase == "ready" || j.counts.Phase == "cancelled")) {
		return nil, &apiError{409, "SCAN_STATE"}
	}
	ctx, cancel := context.WithCancel(parent)
	j.cancel = cancel
	j.started = time.Now()
	j.counts.Phase = "scanning"
	if duplicate {
		j.counts.Reason = ""
		j.counts.Errors = j.scanErrors
		j.counts.Skipped = slices.Clone(j.scanSkipped)
		j.counts.Phase = "sizing"
		j.counts.Groups = 0
		j.counts.Redundant = 0
		j.counts.Compared = 0
		j.counts.Candidates = 0
		j.groups = nil
	}
	return ctx, nil
}
func (j *job) run(ctx context.Context, src source, duplicate bool) {
	if duplicate {
		j.compare(ctx, src)
	} else {
		j.scan(ctx, src)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.counts.Elapsed = time.Since(j.started).Milliseconds()
	j.counts.Current = ""
	if !duplicate {
		j.scanErrors = j.counts.Errors
		j.scanSkipped = slices.Clone(j.counts.Skipped)
	}
	j.counts.Phase = "done"
	if ctx.Err() != nil {
		j.counts.Phase = "cancelled"
		if duplicate {
			j.counts.Phase = "comparisonCancelled"
			j.groups = nil
			j.counts.Groups = 0
			j.counts.Redundant = 0
		}
	}
	j.cancel()
	j.cancel = nil
}

// Stable descending order with one byte per pass. The scratch space becomes
// per-file linkage in the view or group IDs during duplicate analysis.
func (s *index) sortBySize(ctx context.Context, ids, scratch []int32, largest int64) []int32 {
	out := scratch[:len(ids)]
	for shift := 0; largest>>shift != 0; shift += 8 {
		var bins [256]int
		for i, id := range ids {
			if i%4096 == 0 && ctx.Err() != nil {
				return nil
			}
			bins[byte(s.file(int(id)).size>>shift)]++
		}
		offset := 0
		for i := 255; i >= 0; i-- {
			bins[i], offset = offset, offset+bins[i]
		}
		for i, id := range ids {
			if i%4096 == 0 && ctx.Err() != nil {
				return nil
			}
			b := byte(s.file(int(id)).size >> shift)
			out[bins[b]] = id
			bins[b]++
		}
		ids, out = out, ids
	}
	if len(ids) > 0 && &ids[0] == &scratch[0] {
		copy(out, ids)
		ids = out
	}
	clear(scratch)
	return ids
}
