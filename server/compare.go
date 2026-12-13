package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"slices"

	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
)

const sampleWidth = 32 << 10

// Sort compact negative file IDs by descending size. The scratch slice is
// reused for the final group numbers. Byte passes leave cancellation points
// throughout sizing, even for millions of randomly ordered files.
func (j *job) bySize(ctx context.Context, scratch []int32) []int32 {
	ids := make([]int32, 0, len(scratch))
	var largest int64
	for i := range scratch {
		if i%4096 == 0 && ctx.Err() != nil {
			return nil
		}
		if size := j.file(-i - 1).size; size > 0 {
			ids = append(ids, int32(-i-1))
			largest = max(largest, size)
		}
	}
	return j.index.sortBySize(ctx, ids, scratch, largest)
}

type fileDigest struct {
	id  int32
	sum [sha256.Size]byte
}

func compareStatus(err error) int {
	var api *apiError
	if errors.As(err, &api) {
		return api.status
	}
	status, _ := nasfiles.ErrorInfo(err)
	return status
}

// TOS supports both intervals in one multipart request. If a device ignores
// Range, read just the head sequentially. Never retry a denied or changed file.
func sampleFile(ctx context.Context, f verifiedFile, size int64, buf []byte, ranges *bool) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	head, tail := buf[:sampleWidth], buf[sampleWidth:sampleWidth*2]
	if *ranges {
		var err error
		if multi, ok := f.(interface{ ReadRanges(...nasfiles.Range) error }); ok {
			err = multi.ReadRanges(nasfiles.Range{Offset: 0, Data: head}, nasfiles.Range{Offset: size - sampleWidth, Data: tail})
		} else {
			for _, part := range []nasfiles.Range{{Offset: 0, Data: head}, {Offset: size - sampleWidth, Data: tail}} {
				if ctx.Err() != nil {
					return sum, ctx.Err()
				}
				var n int
				n, err = f.ReadAt(part.Data, part.Offset)
				if err != nil {
					break
				}
				if n != len(part.Data) {
					return sum, io.ErrUnexpectedEOF
				}
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return sum, ctx.Err()
			}
			if status := compareStatus(err); (status != 502 && status != 503) || errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
				return sum, err
			}
			*ranges = false
		}
	}
	if !*ranges {
		for remaining := head; len(remaining) > 0; {
			if ctx.Err() != nil {
				return sum, ctx.Err()
			}
			n, err := f.Read(remaining)
			if err != nil {
				return sum, err
			}
			if n == 0 {
				return sum, io.ErrNoProgress
			}
			remaining = remaining[n:]
		}
	} else {
		s := sha256.Sum256(tail)
		copy(sum[16:], s[:16])
	}
	s := sha256.Sum256(head)
	copy(sum[:16], s[:16])
	return sum, nil
}

// Check every returned error, including errors delivered together with the
// final bytes. ReadFull/CopyN alone can suppress those errors.
func hashFile(ctx context.Context, f io.Reader, size int64, buf []byte) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	h := sha256.New()
	for {
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		n, err := f.Read(buf[:min(int64(len(buf)), max(1, size))])
		if int64(n) > size {
			return sum, nasfiles.ErrFileChanged
		}
		if n > 0 {
			h.Write(buf[:n])
			size -= int64(n)
		}
		if err == io.EOF {
			if size != 0 {
				return sum, io.ErrUnexpectedEOF
			}
			h.Sum(sum[:0])
			return sum, nil
		}
		if err != nil {
			return sum, err
		}
		if n == 0 {
			return sum, io.ErrNoProgress
		}
	}
}

// Small files bypass sampling. Every published match uses all 256 bits of
// a complete digest, with a fresh metadata check after I/O.
func (j *job) compare(ctx context.Context, src source) {
	groups := make([]int32, j.counts.Files)
	ids := j.bySize(ctx, groups)
	if ctx.Err() != nil {
		return
	}
	size := func(id int32) int64 { return j.file(int(id)).size }
	keep := ids[:0]
	samples, maxGroup := 0, 0
	for i := 0; i < len(ids); {
		if ctx.Err() != nil {
			return
		}
		end := i + 1
		sz := size(ids[i])
		for end < len(ids) && size(ids[end]) == sz {
			end++
		}
		if end-i > 1 {
			keep = append(keep, ids[i:end]...)
			maxGroup = max(maxGroup, end-i)
			if sz > 2*sampleWidth {
				samples += end - i
			}
		}
		i = end
	}
	// Reuse one fixed-size, pointer-free table for the largest size cohort.
	// No map growth or retained path strings when many files share a size.
	table := make([]fileDigest, maxGroup)
	buf := make([]byte, 256<<10)
	ranges := true
	check := func(id int32, sample bool) (fileDigest, error) {
		entry := j.entry(int(id))
		j.mu.Lock()
		j.counts.Current = entry.Path
		j.mu.Unlock()
		d := fileDigest{id: id}
		f, err := src.Open(ctx, entry)
		if err == nil {
			if sample {
				d.sum, err = sampleFile(ctx, f, entry.Size, buf, &ranges)
			} else {
				d.sum, err = hashFile(ctx, f, entry.Size, buf)
			}
			if err == nil && ctx.Err() == nil {
				err = f.Verify()
			}
			if closed := f.Close(); err == nil {
				err = closed
			}
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		j.counts.Compared++
		if err != nil && ctx.Err() == nil {
			if compareStatus(err) == 401 {
				j.counts.Reason = "SESSION"
				j.cancel()
			}
			j.skip(entry.Path)
		}
		return d, err
	}

	var count int32
	var redundant int64
	for _, sample := range []bool{true, false} {
		j.mu.Lock()
		j.counts.Compared = 0
		if sample {
			j.counts.Phase = "sample"
			j.counts.Candidates = samples
		} else {
			j.counts.Phase = "hash"
			j.counts.Candidates = len(keep)
		}
		j.mu.Unlock()
		next := keep[:0]
		for i := 0; i < len(keep); {
			if ctx.Err() != nil {
				return
			}
			sz := size(keep[i])
			if sample && sz <= 2*sampleWidth {
				next = append(next, keep[i:]...)
				break
			}
			rows := table[:0]
			for i < len(keep) && size(keep[i]) == sz {
				if ctx.Err() != nil {
					return
				}
				if row, err := check(keep[i], sample); err == nil {
					rows = append(rows, row)
				}
				i++
			}
			if ctx.Err() != nil {
				return
			}
			// Never compare unlike samples if support failed mid-cohort.
			if sample && !ranges {
				for k := range rows {
					clear(rows[k].sum[16:])
				}
			}
			slices.SortFunc(rows, func(a, b fileDigest) int { return bytes.Compare(a.sum[:], b.sum[:]) })
			for start := 0; start < len(rows); {
				if ctx.Err() != nil {
					return
				}
				end := start + 1
				for end < len(rows) && rows[start].sum == rows[end].sum {
					end++
				}
				if end-start > 1 {
					if !sample {
						count++
						redundant += sz * int64(end-start-1)
					}
					for _, row := range rows[start:end] {
						if sample {
							next = append(next, row.id)
						} else {
							groups[-row.id-1] = count
						}
					}
				}
				start = end
			}
		}
		keep = next
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	j.groups = groups
	j.counts.Groups = int(count)
	j.counts.Redundant = redundant
}
