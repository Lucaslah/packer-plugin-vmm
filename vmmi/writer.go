package vmmi

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/adler32"
	"io"
	"runtime"
	"sync"
)

type Options struct {
	CompressionLevel int
	Parallelism      int
}

type Result struct {
	Manifest Manifest
	Grains   int
	Size     int64
}

type grainJob struct {
	index int64
	done  chan grainResult
}

type grainResult struct {
	data    []byte
	adler32 uint32
	err     error
}

func DefaultOptions() Options {
	return Options{CompressionLevel: flate.DefaultCompression, Parallelism: runtime.NumCPU()}
}

func Write(ctx context.Context, w io.Writer, source Source, manifest Manifest, options Options) (Result, error) {
	manifest.VirtualSize = source.Size()
	if err := validate(manifest); err != nil {
		return Result{}, err
	}
	if manifest.Labels == nil {
		manifest.Labels = map[string]string{}
	}
	if manifest.Properties == nil {
		manifest.Properties = map[string]string{}
	}
	if options.Parallelism < 1 {
		options.Parallelism = 1
	}
	if options.CompressionLevel < flate.HuffmanOnly || options.CompressionLevel > flate.BestCompression {
		return Result{}, fmt.Errorf("compression level %d is outside %d to %d", options.CompressionLevel, flate.HuffmanOnly, flate.BestCompression)
	}
	ranges, err := source.DataRanges()
	if err != nil {
		return Result{}, err
	}

	out := &countingWriter{w: w}
	header := make([]byte, HeaderSize)
	copy(header, headerMagic)
	binary.LittleEndian.PutUint32(header[8:], Version)
	if _, err := out.Write(header); err != nil {
		return Result{}, err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan grainJob)
	ordered := make(chan grainJob, options.Parallelism*2)
	var workers sync.WaitGroup
	for range options.Parallelism {
		workers.Add(1)
		go func() {
			defer workers.Done()
			buffer := make([]byte, manifest.GrainSize)
			zero := make([]byte, manifest.GrainSize)
			for job := range jobs {
				job.done <- compressGrain(source, job.index, buffer, zero, options.CompressionLevel)
			}
		}()
	}
	go func() {
		defer close(ordered)
		defer close(jobs)
		for _, index := range grainIndexes(ranges, int64(manifest.GrainSize)) {
			job := grainJob{index: index, done: make(chan grainResult, 1)}
			select {
			case ordered <- job:
			case <-ctx.Done():
				return
			}
			select {
			case jobs <- job:
			case <-ctx.Done():
				job.done <- grainResult{err: ctx.Err()}
				return
			}
		}
	}()

	var index bytes.Buffer
	entry := make([]byte, IndexEntrySize)
	grains := 0
	var writeErr error
	for job := range ordered {
		result := <-job.done
		if writeErr != nil {
			continue
		}
		if result.err != nil {
			writeErr = result.err
			cancel()
			continue
		}
		if result.data == nil {
			continue
		}
		binary.LittleEndian.PutUint64(entry, uint64(job.index))
		binary.LittleEndian.PutUint64(entry[8:], uint64(out.n))
		binary.LittleEndian.PutUint32(entry[16:], uint32(len(result.data)))
		binary.LittleEndian.PutUint32(entry[20:], result.adler32)
		index.Write(entry)
		if _, err := out.Write(result.data); err != nil {
			writeErr = err
			cancel()
			continue
		}
		grains++
	}
	workers.Wait()
	if writeErr != nil {
		return Result{}, writeErr
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		return Result{}, err
	}
	indexOffset := out.n
	indexBytes := index.Bytes()
	if _, err := out.Write(indexBytes); err != nil {
		return Result{}, err
	}
	manifestOffset := out.n
	if _, err := out.Write(manifestBytes); err != nil {
		return Result{}, err
	}
	footer := make([]byte, FooterSize)
	indexHash := sha256.Sum256(indexBytes)
	manifestHash := sha256.Sum256(manifestBytes)
	binary.LittleEndian.PutUint64(footer, uint64(indexOffset))
	binary.LittleEndian.PutUint64(footer[8:], uint64(len(indexBytes)))
	copy(footer[16:48], indexHash[:])
	binary.LittleEndian.PutUint64(footer[48:], uint64(manifestOffset))
	binary.LittleEndian.PutUint64(footer[56:], uint64(len(manifestBytes)))
	copy(footer[64:96], manifestHash[:])
	copy(footer[96:], footerMagic)
	if _, err := out.Write(footer); err != nil {
		return Result{}, err
	}
	return Result{Manifest: manifest, Grains: grains, Size: out.n}, nil
}

func validate(manifest Manifest) error {
	size := manifest.GrainSize
	if size < MinGrainSize || size > MaxGrainSize || size&(size-1) != 0 {
		return fmt.Errorf("grain size %d must be a power of two from %d to %d", size, MinGrainSize, MaxGrainSize)
	}
	if manifest.VirtualSize <= 0 || manifest.VirtualSize%int64(size) != 0 {
		return fmt.Errorf("disk size %d must be a positive multiple of the grain size %d; resize the disk first", manifest.VirtualSize, size)
	}
	if manifest.Architecture == "" {
		return fmt.Errorf("architecture is required")
	}
	if manifest.Firmware != "uefi" && manifest.Firmware != "bios" {
		return fmt.Errorf("firmware %q must be uefi or bios", manifest.Firmware)
	}
	return nil
}

func grainIndexes(ranges []Range, grainSize int64) []int64 {
	var indexes []int64
	for _, r := range ranges {
		if r.Length <= 0 {
			continue
		}
		first := r.Offset / grainSize
		last := (r.Offset + r.Length - 1) / grainSize
		if len(indexes) > 0 && indexes[len(indexes)-1] >= first {
			first = indexes[len(indexes)-1] + 1
		}
		for i := first; i <= last; i++ {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

func compressGrain(source Source, index int64, buffer []byte, zero []byte, level int) grainResult {
	n, err := source.ReadAt(buffer, index*int64(len(buffer)))
	if err != nil && err != io.EOF {
		return grainResult{err: err}
	}
	clear(buffer[n:])
	if bytes.Equal(buffer, zero) {
		return grainResult{}
	}
	var compressed bytes.Buffer
	deflate, err := flate.NewWriter(&compressed, level)
	if err != nil {
		return grainResult{err: err}
	}
	if _, err := deflate.Write(buffer); err != nil {
		return grainResult{err: err}
	}
	if err := deflate.Close(); err != nil {
		return grainResult{err: err}
	}
	return grainResult{data: compressed.Bytes(), adler32: adler32.Checksum(buffer)}
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
