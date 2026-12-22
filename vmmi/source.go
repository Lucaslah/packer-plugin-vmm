package vmmi

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

type Source interface {
	io.ReaderAt
	Size() int64
	DataRanges() ([]Range, error)
}

type FileSource struct {
	file *os.File
	size int64
}

func OpenFile(path string) (*FileSource, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &FileSource{file: file, size: info.Size()}, nil
}

func (s *FileSource) ReadAt(p []byte, offset int64) (int, error) {
	return s.file.ReadAt(p, offset)
}

func (s *FileSource) Size() int64 {
	return s.size
}

func (s *FileSource) Close() error {
	return s.file.Close()
}

func (s *FileSource) DataRanges() ([]Range, error) {
	var ranges []Range
	fd := int(s.file.Fd())
	offset := int64(0)
	for offset < s.size {
		data, err := unix.Seek(fd, offset, unix.SEEK_DATA)
		if errors.Is(err, unix.ENXIO) {
			break
		}
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
			return []Range{{Offset: 0, Length: s.size}}, nil
		}
		if err != nil {
			return nil, err
		}
		hole, err := unix.Seek(fd, data, unix.SEEK_HOLE)
		if err != nil {
			return nil, err
		}
		if hole > s.size {
			hole = s.size
		}
		ranges = append(ranges, Range{Offset: data, Length: hole - data})
		offset = hole
	}
	return ranges, nil
}

type MemorySource []byte

func (s MemorySource) ReadAt(p []byte, offset int64) (int, error) {
	if offset >= int64(len(s)) {
		return 0, io.EOF
	}
	n := copy(p, s[offset:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (s MemorySource) Size() int64 {
	return int64(len(s))
}

func (s MemorySource) DataRanges() ([]Range, error) {
	return []Range{{Offset: 0, Length: int64(len(s))}}, nil
}
