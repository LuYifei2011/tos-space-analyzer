package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
	"golang.org/x/sys/unix"
)

type compareInput struct {
	source
	open func(item) (verifiedFile, error)
}

func (s compareInput) Open(_ context.Context, e item) (verifiedFile, error) { return s.open(e) }

type compareFile struct {
	*bytes.Reader
	rangeErr, verifyErr error
}

func (f compareFile) ReadRanges(parts ...nasfiles.Range) error {
	if f.rangeErr != nil {
		return f.rangeErr
	}
	for _, p := range parts {
		if _, err := f.ReadAt(p.Data, p.Offset); err != nil {
			return err
		}
	}
	return nil
}
func (f compareFile) Verify() error { return f.verifyErr }
func (f compareFile) Close() error  { return nil }

func compareJob(t *testing.T, entries []item) *job {
	t.Helper()
	j := newJob([]item{{Name: "share", Path: "/share", Dir: true}}, new(atomic.Int64))
	if err := j.appendPage(1, entries); err != nil {
		t.Fatal(err)
	}
	j.counts.Phase = "done"
	return j
}

func runComparison(t *testing.T, j *job, src source) {
	t.Helper()
	ctx, err := j.begin(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	j.run(ctx, src, true)
}

func TestSamplingAndRangeFallback(t *testing.T) {
	// Three files have identical 32 KiB ends. Only two are identical all the
	// way through; a fourth differs solely in its final byte.
	const size = 100_000
	original := make([]byte, size)
	middle := bytes.Clone(original)
	middle[50_000] = 1
	tail := bytes.Clone(original)
	tail[size-1] = 2
	content := map[string][]byte{"original": original, "copy": original, "middle": middle, "tail": tail, "tiny": []byte("abc"), "tiny2": []byte("abc")}
	entries := []item{{Name: "original", Size: size}, {Name: "tiny", Size: 3}, {Name: "copy", Size: size}, {Name: "middle", Size: size}, {Name: "tail", Size: size}, {Name: "tiny2", Size: 3}, {Name: "empty"}, {Name: "empty2"}, {Name: "unique", Size: 1 << 34}}
	for _, test := range []struct {
		name      string
		reject    bool
		fullReads int
	}{
		{"supported", false, 5}, {"range rejected midway", true, 6},
	} {
		t.Run(test.name, func(t *testing.T) {
			j := compareJob(t, entries)
			var samples, full int
			src := compareInput{open: func(e item) (verifiedFile, error) {
				body, ok := content[e.Name]
				if !ok {
					t.Fatalf("read a unique-size or empty file: %q", e.Name)
				}
				f := compareFile{Reader: bytes.NewReader(body)}
				switch j.status().Phase {
				case "sample":
					samples++
					if test.reject && samples == 2 {
						f.rangeErr = errors.ErrUnsupported
					}
				case "hash":
					full++
				}
				return f, nil
			}}
			runComparison(t, j, src)
			p := j.status()
			if p.Groups != 2 || p.Redundant != 100_003 || p.Errors != 0 || samples != 4 || full != test.fullReads {
				t.Fatalf("%+v, samples %d, full %d", p, samples, full)
			}
			g := j.groups
			if g[0] == 0 || g[0] != g[2] || g[1] == 0 || g[1] != g[5] || g[1] == g[0] || g[3] != 0 || g[4] != 0 {
				t.Fatalf("wrong duplicate membership: %v", g)
			}
		})
	}
}

type finalReadFailure struct{ compareFile }

func (f finalReadFailure) Read(p []byte) (int, error) {
	n, _ := f.Reader.Read(p)
	return n, io.ErrUnexpectedEOF
}

func TestRejectFailedOrChangedCopies(t *testing.T) {
	entries := []item{{Name: "good", Size: 3}, {Name: "truncated", Size: 3}, {Name: "grew", Size: 3}, {Name: "late error", Size: 3}, {Name: "changed", Size: 3}, {Name: "denied", Size: 3}}
	j := compareJob(t, entries)
	runComparison(t, j, compareInput{open: func(e item) (verifiedFile, error) {
		f := compareFile{Reader: bytes.NewReader([]byte("abc"))}
		switch e.Name {
		case "truncated":
			f.Reader = bytes.NewReader([]byte("ab"))
		case "grew":
			f.Reader = bytes.NewReader([]byte("abcd"))
		case "late error":
			return finalReadFailure{f}, nil
		case "changed":
			f.verifyErr = nasfiles.ErrFileChanged
		case "denied":
			return nil, &apiError{409, "FILE_ACCESS_DENIED"}
		}
		return f, nil
	}})
	if p := j.status(); p.Errors != 5 || p.Groups != 0 || p.Redundant != 0 || p.Phase != "done" {
		t.Fatalf("invalid comparison result: %+v", p)
	}
}

func TestStopComparison(t *testing.T) {
	for _, reason := range []string{"", "SESSION"} {
		t.Run("stop-"+reason, func(t *testing.T) {
			j := compareJob(t, []item{{Name: "a", Size: 100000}, {Name: "b", Size: 100000}})
			opens := 0
			runComparison(t, j, compareInput{open: func(e item) (verifiedFile, error) {
				opens++
				if reason == "SESSION" {
					return compareFile{rangeErr: &apiError{401, "TOS_SESSION_EXPIRED"}}, nil
				}
				j.stop()
				return nil, context.Canceled
			}})
			if p := j.status(); opens != 1 || p.Phase != "comparisonCancelled" || p.Reason != reason || p.Groups != 0 || p.Redundant != 0 {
				t.Fatalf("unexpected result after %d opens: %+v", opens, p)
			}
		})
	}
}

func TestMillionDuplicates(t *testing.T) {
	if os.Getenv("SPACE_SCALE") != "1" {
		t.Skip("set SPACE_SCALE=1 to stress a single million-file size group")
	}
	j := compareJob(t, nil)
	page := make([]item, 1000)
	for batch := range 1000 {
		for i := range page {
			page[i] = item{Name: strconv.Itoa(batch*1000 + i), Size: 4}
		}
		if err := j.appendPage(1, page); err != nil {
			t.Fatal(err)
		}
	}
	// Generate each 4-byte stream on demand. File N and N+500,000 are the
	// only identical pair for each N in [0,500,000).
	src := compareInput{open: func(e item) (verifiedFile, error) {
		number, err := strconv.Atoi(e.Name)
		if err != nil {
			return nil, err
		}
		var data [4]byte
		binary.LittleEndian.PutUint32(data[:], uint32(number%500_000))
		return compareFile{Reader: bytes.NewReader(data[:])}, nil
	}}
	runtime.GC()
	started := time.Now()
	runComparison(t, j, src)
	elapsed := time.Since(started)
	p := j.status()
	if p.Groups != 500_000 || p.Redundant != 2_000_000 || p.Compared != 1_000_000 || p.Errors != 0 {
		t.Fatalf("%+v", p)
	}
	for i := range 500_000 {
		if j.groups[i] == 0 || j.groups[i] != j.groups[i+500_000] {
			t.Fatalf("lost pair %d", i)
		}
	}
	var usage unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err == nil {
		peak := float64(usage.Maxrss)
		if runtime.GOOS == "linux" {
			peak *= 1024
		}
		t.Logf("compare=%s groups=%d logical redundant=%d process peak RSS=%.2f MiB", elapsed, p.Groups, p.Redundant, peak/(1<<20))
	}
}
