package main

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Two shares × 500 folders × 1,000 files. Only the metadata source is
// synthetic. Materialize one page per reader, never a second full index.
type millionSource struct {
	halfway chan struct{}
	emitted atomic.Int64
}

func (*millionSource) Roots(context.Context) ([]item, error) {
	return []item{
		{Name: "影视", Path: "/Volume1/影视", Dir: true},
		{Name: "素材", Path: "/Volume2/素材", Dir: true},
	}, nil
}

func (*millionSource) Open(context.Context, item) (verifiedFile, error) {
	panic("metadata scans must not open files")
}

func (s *millionSource) List(ctx context.Context, dir string, emit func([]item) error) error {
	base := path.Base(dir)
	if base == "影视" || base == "素材" {
		offset := 0
		if base == "素材" {
			offset = 500
		}
		dirs := make([]item, 500)
		for i := range dirs {
			name := "批次" + strconv.Itoa(offset+i)
			dirs[i] = item{Name: name, Path: dir + "/" + name, Dir: true}
		}
		return emit(dirs)
	}

	id, err := strconv.Atoi(strings.TrimPrefix(base, "批次"))
	if err != nil {
		return err
	}
	// Distinct sizes in a seeded random order. Each size rank 0...999,999
	// appears exactly once, so ground truth is an arithmetic series.
	slots := rand.New(rand.NewPCG(uint64(id), 20261213)).Perm(1000)
	extensions := [...]string{"mkv", "jpg", "zip", "flac", "pdf"}
	modified := [...]int64{1640995200, 1735689600} // January 2022 and January 2025
	page := make([]item, len(slots))
	for i, slot := range slots {
		if err := ctx.Err(); err != nil {
			return err
		}
		rank := int64(slot*1000 + id)
		name := "家庭资料归档_" + strconv.FormatInt(rank, 10) + "." + extensions[slot%5]
		page[i] = item{Name: name, Path: dir + "/" + name, Size: rank*10000 + 123, Modified: modified[slot%2]}
	}
	if err := emit(page); err != nil {
		return err
	}
	if s.halfway != nil {
		// Simulate an upstream that is waiting for more data but observes
		// cancellation. Other workers may still be generating their pages.
		if n := s.emitted.Add(int64(len(page))); n >= 500_000 {
			if n == 500_000 {
				close(s.halfway)
			}
			<-ctx.Done()
			return ctx.Err()
		}
	}
	return nil
}

func TestMillion(t *testing.T) {
	if os.Getenv("SPACE_SCALE") != "1" {
		t.Skip("set SPACE_SCALE=1 to measure a million streamed metadata entries")
	}
	t.Logf("%s %s/%s GOMAXPROCS=%d GOMEMLIMIT=%q", runtime.Version(), runtime.GOOS,
		runtime.GOARCH, runtime.GOMAXPROCS(0), os.Getenv("GOMEMLIMIT"))

	startScan := func(src *millionSource) (*job, <-chan struct{}) {
		t.Helper()
		roots, err := src.Roots(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		j := newJob(roots, new(atomic.Int64))
		ctx, err := j.begin(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			j.run(ctx, src, false)
		}()
		return j, done
	}
	const mib = 1 << 20
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	base := heap()
	started := time.Now()
	j, done := startScan(&millionSource{})
	<-done
	buildTime := time.Since(started)
	indexHeap := heap()
	const total int64 = 4_999_995_123_000_000
	st := j.status()
	if st.Phase != "done" || st.Files != 1_000_000 || st.Dirs != 1002 || st.Scanned != 1002 || st.Errors != 0 || st.Total != total {
		t.Fatalf("incomplete scan: %+v", st)
	}
	t.Logf("scan=%s files=%d bytes=%d retained index=%.2f MiB", buildTime, st.Files, st.Total, float64(indexHeap-base)/mib)
	view := func(label string, q query) result {
		t.Helper()
		started := time.Now()
		v, err := j.view(t.Context(), q)
		elapsed := time.Since(started)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s=%s count=%d bytes=%d JSON=%d B", label, elapsed, v.Count, v.Total, len(wire))
		return v
	}
	first := view("first view", query{Limit: 80})
	if first.Total != total || first.Count != 1_000_000 || first.TreeCount != 2 ||
		len(first.Rows) != 80 || first.Rows[0].Size != 9_999_990_123 {
		t.Fatal("incorrect unfiltered count, tree or top file")
	}
	for _, key := range []string{"kind", "ext", "age", "size"} {
		var count int
		var bytes int64
		for _, b := range first.Stats[key] {
			count += b.Count
			bytes += b.Size
		}
		if count != 1_000_000 || bytes != total {
			t.Fatalf("%s totals: count=%d bytes=%d", key, count, bytes)
		}
	}
	t.Logf("retained index + view cache=%.2f MiB", float64(heap()-base)/mib)
	last := view("last page", query{Offset: 999_920, Limit: 80})
	if len(last.Rows) != 80 || last.Rows[79].Size != 123 {
		t.Fatal("missing smallest file on last page")
	}

	// In the first share only, 50 old MKVs per directory exceed 5 GB.
	minimum, cutoff := int64(5_000_000_000), int64(1704067200)
	q := query{Filter: filter{Folder: "影视", Ext: "mkv", Kind: "video", Before: &cutoff, Min: &minimum}}
	matches := view("cold MKV query", q)
	if matches.Count != 25_000 || matches.Total != 186_312_378_075_000 || len(matches.Rows) == 0 ||
		matches.Rows[0].Path != "/Volume1/影视/批次499/家庭资料归档_990499.mkv" {
		t.Fatal("incorrect results for combined folder/extension/type/date/size filters")
	}
	var usage unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err == nil {
		peak := float64(usage.Maxrss)
		if runtime.GOOS == "linux" {
			peak *= 1024
		}
		t.Logf("peak process RSS through query=%.2f MiB", peak/mib)
	}
	runtime.KeepAlive(j)

	// Stop an independent scan during in-flight metadata requests.
	runtime.GC()
	src := &millionSource{halfway: make(chan struct{})}
	cancelJob, finished := startScan(src)
	select {
	case <-src.halfway:
	case <-finished:
		t.Fatalf("scan ended before cancellation checkpoint: %+v", cancelJob.status())
	}
	started = time.Now()
	cancelJob.stop()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("scan workers did not stop")
	}
	elapsed := time.Since(started)
	partial := cancelJob.status()
	if partial.Phase != "cancelled" || partial.Files < 500_000 || partial.Files >= 1_000_000 {
		t.Fatalf("incorrect cancelled scan state: %+v", partial)
	}
	t.Logf("stop to workers joined=%s files retained=%d", elapsed, partial.Files)
}
