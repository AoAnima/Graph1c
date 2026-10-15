package hbk

import (
	"errors"
	"io"
)

// Segment — кусок логического потока, лежащий подряд в файле.
type Segment struct {
	Off int64 // смещение в файле
	Len int64 // длина
}

// SegmentedReaderAt склеивает несколько непересекающихся участков файла в один
// логический поток и отдаёт его через io.ReaderAt.
//
// Нужен потому, что zip внутри контейнера HSI может быть нарезан по границам
// блоков: между двумя частями архива физически лежит 31-байтный текстовый
// заголовок блока. archive/zip требует именно io.ReaderAt с непрерывной
// адресацией, поэтому такое «прореживание» скрывается от него здесь.
type SegmentedReaderAt struct {
	r    io.ReaderAt
	segs []Segment

	// starts[i] — логическое смещение начала segments[i].
	starts []int64
	total  int64
}

// NewSegmentedReaderAt собирает ReaderAt по списку участков.
func NewSegmentedReaderAt(r io.ReaderAt, segs []Segment) *SegmentedReaderAt {
	s := &SegmentedReaderAt{r: r}
	s.Reset(segs)
	return s
}

// Reset пересобирает отображение под новый список участков.
func (s *SegmentedReaderAt) Reset(segs []Segment) {
	s.segs = segs
	s.starts = make([]int64, len(segs))
	s.total = 0
	for i, seg := range segs {
		s.starts[i] = s.total
		s.total += seg.Len
	}
}

// Size — суммарная логическая длина.
func (s *SegmentedReaderAt) Size() int64 { return s.total }

// ReadAt реализует io.ReaderAt поверх сегментов.
func (s *SegmentedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("hbk: отрицательное смещение")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off >= s.total {
		return 0, io.EOF
	}
	if off+int64(len(p)) > s.total {
		// как io.SectionReader: читаем сколько есть, без ошибки
		p = p[:s.total-off]
	}

	read := 0
	cur := off
	for read < len(p) {
		i, inner := s.locate(cur)
		if i < 0 {
			return read, io.EOF
		}
		seg := s.segs[i]
		want := seg.Len - inner
		if want > int64(len(p)-read) {
			want = int64(len(p) - read)
		}
		n, err := s.r.ReadAt(p[read:read+int(want)], seg.Off+inner)
		read += n
		cur += int64(n)
		if err != nil {
			return read, err
		}
		if n == 0 {
			return read, io.ErrUnexpectedEOF
		}
	}
	return read, nil
}

// locate возвращает индекс сегмента и смещение внутри него.
func (s *SegmentedReaderAt) locate(off int64) (int, int64) {
	lo, hi := 0, len(s.segs)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if s.starts[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo < 0 || lo >= len(s.segs) {
		return -1, 0
	}
	return lo, off - s.starts[lo]
}
