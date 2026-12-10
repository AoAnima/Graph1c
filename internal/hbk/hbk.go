// Package hbk читает архивы справки 1С:Предприятия (*.hbk).
//
// Формат контейнера коротко:
//
//	0x00  uint32 — признак/версия, не сигнатура
//	      uint32 — размер страницы (обычно 512)
//	      uint32 — счётчик (у разных файлов разный)
//	      uint32 — ноль
//	0x10  блоки подряд, без зазоров, до конца файла
//
// Блок — это ТЕКСТОВЫЙ заголовок в 31 байт и полезная нагрузка:
//
//	"\r\n%08x %08x %08x \r\n"
//	          поле1  поле2  поле3
//
// поле2 — длина нагрузки в байтах, поле3 — смещение связанного блока либо
// 0x7FFFFFFF. Один или несколько блоков содержат zip-архивы, это и есть
// справка; остальные блоки — служебные страницы индекса.
//
// Про первое поле. Первая версия парсера принимала за сигнатуру FF FF FF 7F
// и отказывалась на всём, кроме shcntx. На деле это обычное значение поля:
// у shcntx_ru.hbk оно 0x7FFFFFFF, у shquery_ru.hbk — 0x00028CCD, у
// shlang_ru.hbk — 0x00015725, у 1cv8_ru.hbk — 0x001D2338. Структура блоков
// при этом идентична.
//
// Настоящая проверка формата — не поле, а ТИЛИНГА: каждый блок обязан
// начинаться с заголовка ровно там, где кончился предыдущий, и дойти до EOF.
// Случайный файл рассыплется на первом же блоке, так что проверка строгая и
// дешёвая. Ошибка ErrNotHSI означает именно «структура блоков не сложилась».
//
// Известные грабли при доработке:
//
//   - создавать SegmentedReaderAt литералом структуры нельзя: поля starts
//     и total останутся нулевыми, и ReadAt вернёт EOF на любом смещении;
//   - блоки плитят файл без зазоров. Зазор означает, что формат не тот, и
//     калибровать парсер дальше бессмысленно.
package hbk

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

const (
	// containerHeaderLen — длина шапки контейнера: четыре uint32.
	containerHeaderLen = 16

	// recordHeaderLen — длина текстового заголовка блока:
	// "\r\n" + 8 hex + " " + 8 hex + " " + 8 hex + " " + "\r\n".
	recordHeaderLen = 31

	// noNext — значение третьего поля, означающее «связанного блока нет».
	noNext = 0x7FFFFFFF

	// zipLocalHeader — локальный заголовок zip.
	zipLocalHeader = "PK\x03\x04"

	// eocdSignature — подпись End Of Central Directory.
	eocdSignature = "PK\x05\x06"
)

// ErrNotHSI — файл не разбирается как контейнер блоков справки 1С.
var ErrNotHSI = errors.New("hbk: блоки не складываются в контейнер справки 1С")

// Record — один блок контейнера.
type Record struct {
	// HeaderOffset — смещение текстового заголовка блока в файле.
	HeaderOffset int64
	// PayloadOffset — смещение полезной нагрузки в файле.
	PayloadOffset int64
	// Length — длина полезной нагрузки в байтах (второе поле заголовка).
	Length int64
	// Field1 — первое поле заголовка; назначение не документировано.
	Field1 uint32
	// Field3 — третье поле заголовка: смещение связанного блока либо noNext.
	Field3 uint32
}

// File — открытый архив справки 1С.
type File struct {
	f       *os.File
	size    int64
	flag0   uint32
	pageLen uint32
	counter uint32
	records []Record
	segs    []Segment
	zr      *zip.Reader
	// индекс — имя документа → запись архива. Строится один раз в New:
	// линейный поиск по 50 тыс. записей на каждый документ — это больше
	// миллиарда сравнений за загрузку справки.
	индекс map[string]*zip.File
}

// Open открывает .hbk и находит внутри zip-архив с документацией.
func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	fl, err := New(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return fl, nil
}

// New разбирает уже открытый файл .hbk.
func New(f *os.File) (*File, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fl := &File{f: f, size: st.Size()}

	recs, flag0, pageLen, counter, err := parseRecords(f, st.Size())
	if err != nil {
		return nil, err
	}
	fl.records, fl.flag0, fl.pageLen, fl.counter = recs, flag0, pageLen, counter

	segs, err := fl.locateArchive()
	if err != nil {
		return nil, err
	}
	fl.segs = segs

	// NewSegmentedReaderAt обязателен: он заполняет starts и total,
	// литерал структуры здесь оставляет их нулевыми.
	ra := NewSegmentedReaderAt(f, segs)
	zr, err := zip.NewReader(ra, segsTotal(segs))
	if err != nil {
		return nil, fmt.Errorf("hbk: zip внутри контейнера не читается: %w", err)
	}
	fl.zr = zr
	fl.индекс = собратьИндекс(zr)
	return fl, nil
}

// Close закрывает файл.
func (fl *File) Close() error { return fl.f.Close() }

// Size — размер файла .hbk в байтах.
func (fl *File) Size() int64 { return fl.size }

// Flag0 — первое поле шапки контейнера. У shcntx_ru.hbk равно 0x7FFFFFFF,
// у shquery_ru.hbk — 0x00028CCD; назначение поля не документировано.
func (fl *File) Flag0() uint32 { return fl.flag0 }

// Records — все блоки контейнера в порядке следования в файле.
func (fl *File) Records() []Record { return fl.records }

// ArchiveEntries — количество документов в zip-архиве.
func (fl *File) ArchiveEntries() int { return len(fl.zr.File) }

// Entry — один документ архива справки.
type Entry struct {
	Name             string // путь внутри архива, напр. objects/catalog125.html
	UncompressedSize int64
	CompressedSize   int64
	CRC32            uint32
	Method           uint16
	ModTime          string

	// Document — разобранное имя документа без расширения и без id-хвоста.
	Document string
	// ID — числовой идентификатор из имени файла, напр. 4692 для Add4692.html.
	ID string
	// IsTemplate — true для .st (шаблоны методов).
	IsTemplate bool
}

// BlockPreview возвращает первые n байт полезной нагрузки блока — удобно для
// диагностики: видно, начинается ли блок с PK\x03\x04 или PK\x01\x02.
func (fl *File) BlockPreview(r Record, n int) []byte {
	if n <= 0 || r.Length == 0 {
		return nil
	}
	if int64(n) > r.Length {
		n = int(r.Length)
	}
	buf := make([]byte, n)
	if _, err := fl.f.ReadAt(buf, r.PayloadOffset); err != nil {
		return nil
	}
	return buf
}

// Entries возвращает список документов архива.
func (fl *File) Entries() []Entry {
	out := make([]Entry, 0, len(fl.zr.File))
	for _, f := range fl.zr.File {
		doc, id := splitDocID(f.Name)
		out = append(out, Entry{
			Name:             f.Name,
			UncompressedSize: int64(f.UncompressedSize64),
			CompressedSize:   int64(f.CompressedSize64),
			CRC32:            f.CRC32,
			Method:           f.Method,
			ModTime:          f.Modified.String(),
			Document:         doc,
			ID:               id,
			IsTemplate:       hasExt(f.Name, ".st"),
		})
	}
	return out
}

// собратьИндекс строит карту «имя документа → запись архива». При
// дублирующихся именах сохраняется первое вхождение: именно его возвращал
// прежний линейный поиск, и поведение менять нельзя.
func собратьИндекс(zr *zip.Reader) map[string]*zip.File {
	индекс := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if _, есть := индекс[f.Name]; есть {
			continue
		}
		индекс[f.Name] = f
	}
	return индекс
}

// Open возвращает распакованное содержимое документа по имени.
func (fl *File) Open(name string) ([]byte, error) {
	f := fl.индекс[name]
	if f == nil {
		return nil, fmt.Errorf("hbk: документ %q не найден", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// Verify проверяет CRC всех документов и возвращает число ошибок.
func (fl *File) Verify() (int, error) {
	bad := 0
	for _, f := range fl.zr.File {
		rc, err := f.Open()
		if err != nil {
			bad++
			continue
		}
		if _, err := io.Copy(io.Discard, rc); err != nil {
			bad++
		}
		rc.Close()
	}
	return bad, nil
}

// parseRecords разбирает цепочку блоков, плитующих файл с 0x10 до EOF.
//
// Проверка формата именно тут и только тут: каждый блок обязан начинаться
// заголовком ровно там, где кончился предыдущий. Это строгая и дешёвая
// проверка — случайный файл рассыплется на первом же блоке.
func parseRecords(r io.ReaderAt, size int64) ([]Record, uint32, uint32, uint32, error) {
	var head [containerHeaderLen]byte
	if _, err := r.ReadAt(head[:], 0); err != nil {
		return nil, 0, 0, 0, fmt.Errorf("hbk: прочитать шапку: %w", err)
	}
	flag0 := binary.LittleEndian.Uint32(head[0:4])
	pageLen := binary.LittleEndian.Uint32(head[4:8])
	counter := binary.LittleEndian.Uint32(head[8:12])

	if size < containerHeaderLen {
		return nil, 0, 0, 0, ErrNotHSI
	}

	var recs []Record
	off := int64(containerHeaderLen)
	var buf [recordHeaderLen]byte

	for off < size {
		if off+recordHeaderLen > size {
			return nil, 0, 0, 0, fmt.Errorf("hbk: обрыв заголовка блока на 0x%X: %w", off, ErrNotHSI)
		}
		if _, err := r.ReadAt(buf[:], off); err != nil {
			return nil, 0, 0, 0, err
		}
		if buf[0] != '\r' || buf[1] != '\n' || buf[29] != '\r' || buf[30] != '\n' {
			return nil, 0, 0, 0, fmt.Errorf(
				"hbk: на 0x%X ожидался заголовок блока, там % x: %w",
				off, buf[:8], ErrNotHSI)
		}
		f1, err := parseHex32(buf[2:10])
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("hbk: поле 1 на 0x%X: %w", off, err)
		}
		f2, err := parseHex32(buf[11:19])
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("hbk: поле 2 на 0x%X: %w", off, err)
		}
		f3, err := parseHex32(buf[20:28])
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("hbk: поле 3 на 0x%X: %w", off, err)
		}

		ps := off + recordHeaderLen
		length := int64(f2)
		if ps+length > size {
			return nil, 0, 0, 0, fmt.Errorf("hbk: блок на 0x%X выходит за EOF: %w", off, ErrNotHSI)
		}
		recs = append(recs, Record{
			HeaderOffset:  off,
			PayloadOffset: ps,
			Length:        length,
			Field1:        f1,
			Field3:        f3,
		})
		off = ps + length
	}
	if len(recs) == 0 {
		return nil, 0, 0, 0, ErrNotHSI
	}
	return recs, flag0, pageLen, counter, nil
}

// locateArchive находит zip-архив внутри контейнера.
//
// Порядок блоков в файле НЕ совпадает с логическим: центральный каталог
// разорван посреди текста и разложен по блокам вразнобой, а третье поле
// заголовка (f3) хранит настоящую цепочку. Пересборка «все блоки подряд, как
// в файле» даёт мусор.
//
// Алгоритм: строим все максимальные цепочки по f3, каждую пробуем как zip и
// берём первую, которая распалась на записи. Длинные цепочки проверяем
// первыми — так попадаем в основной архив сразу.
func (fl *File) locateArchive() ([]Segment, error) {
	chains := fl.buildChains()
	if len(chains) == 0 {
		return nil, ErrNotHSI
	}

	// Сначала цепочка, в начале которой лежит локальный заголовок zip:
	// почти наверняка это и есть нужная.
	var firstPK [][]Segment
	for _, segs := range chains {
		if len(segs) == 0 {
			continue
		}
		var sig [4]byte
		if _, err := fl.f.ReadAt(sig[:], segs[0].Off); err != nil {
			continue
		}
		if string(sig[:]) == zipLocalHeader {
			firstPK = append(firstPK, segs)
		}
	}

	for _, segs := range firstPK {
		if ok, _ := probeZip(fl.f, segs); ok {
			return segs, nil
		}
	}
	// Ни одна цепочка с явным заголовком не подошла — пробуем остальные.
	for _, segs := range chains {
		if ok, _ := probeZip(fl.f, segs); ok {
			return segs, nil
		}
	}
	return nil, errors.New("hbk: ни одна цепочка блоков не читается как zip")
}

// buildChains разбивает блоки на максимальные цепочки по третьему полю.
// Циклы и отсутствующие связи допускаются: они не должны приводить к зависанию.
func (fl *File) buildChains() [][]Segment {
	byOffset := make(map[int32]int, len(fl.records))
	incoming := make([]bool, len(fl.records))
	for i, r := range fl.records {
		byOffset[int32(r.HeaderOffset)] = i
	}
	for _, r := range fl.records {
		if r.Field3 == noNext {
			continue
		}
		if i, ok := byOffset[int32(r.Field3)]; ok {
			incoming[i] = true
		}
	}

	var chains [][]Segment
	for i := range fl.records {
		if incoming[i] {
			continue
		}
		var chain []int
		chain, _ = followChain(fl.records, byOffset, i)
		if len(chain) > 0 {
			chains = append(chains, fl.segmentsOf(chain))
		}
	}
	// Блоки, не попавшие ни в одну цепочку (цикл без начала), добавляем
	// как отдельные цепочки, иначе они потеряются.
	covered := make(map[int]bool)
	for _, ch := range chains {
		for _, seg := range ch {
			covered[int(seg.Off)] = true
		}
	}
	for i := range fl.records {
		if !covered[int(fl.records[i].PayloadOffset)] {
			chains = append(chains, []Segment{{
				Off: fl.records[i].PayloadOffset, Len: fl.records[i].Length,
			}})
		}
	}
	// Длинные цепочки пробуем первыми.
	sort.SliceStable(chains, func(a, b int) bool {
		return totalLen(chains[a]) > totalLen(chains[b])
	})
	return chains
}

// followChain идёт по f3 от start до конца, возвращая индексы блоков.
func followChain(recs []Record, byOffset map[int32]int, start int) ([]int, map[int]bool) {
	var chain []int
	seen := map[int]bool{}
	cur := start
	for {
		if cur < 0 || cur >= len(recs) || seen[cur] {
			break
		}
		seen[cur] = true
		chain = append(chain, cur)
		next := recs[cur].Field3
		if next == noNext {
			break
		}
		ni, ok := byOffset[int32(next)]
		if !ok {
			break
		}
		cur = ni
	}
	return chain, seen
}

// segmentsOf превращает индексы блоков в участки файла.
func (fl *File) segmentsOf(chain []int) []Segment {
	segs := make([]Segment, 0, len(chain))
	for _, i := range chain {
		r := fl.records[i]
		if r.Length <= 0 {
			continue
		}
		segs = append(segs, Segment{Off: r.PayloadOffset, Len: r.Length})
	}
	return segs
}

func totalLen(segs []Segment) int64 {
	var n int64
	for _, s := range segs {
		n += s.Len
	}
	return n
}

// probeZip проверяет, читается ли набор сегментов как zip.
func probeZip(r io.ReaderAt, segs []Segment) (bool, error) {
	ra := NewSegmentedReaderAt(r, segs)
	zr, err := zip.NewReader(ra, segsTotal(segs))
	if err != nil {
		return false, err
	}
	return len(zr.File) > 0, nil
}

func segsTotal(segs []Segment) int64 {
	var n int64
	for _, s := range segs {
		n += s.Len
	}
	return n
}

func parseHex32(b []byte) (uint32, error) {
	if len(b) != 8 {
		return 0, fmt.Errorf("ожидалось 8 hex-символов, получено %d", len(b))
	}
	var v uint32
	for _, c := range b {
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return 0, fmt.Errorf("недопустимый hex-символ %q", c)
		}
		v = v<<4 | d
	}
	return v, nil
}

// splitDocID отделяет имя документа от числового идентификатора:
// "…/methods/Add4692.html" -> ("Add", "4692").
func splitDocID(path string) (string, string) {
	base := path
	if i := lastSlash(path); i >= 0 {
		base = path[i+1:]
	}
	for _, ext := range []string{".html", ".st", ".htm"} {
		if len(base) > len(ext) && base[len(base)-len(ext):] == ext {
			base = base[:len(base)-len(ext)]
			break
		}
	}
	n := len(base)
	i := n
	for i > 0 && base[i-1] >= '0' && base[i-1] <= '9' {
		i--
	}
	if i == n || i == 0 {
		return base, ""
	}
	return base[:i], base[i:]
}

func hasExt(path, ext string) bool {
	n := len(path)
	return n >= len(ext) && path[n-len(ext):] == ext
}

func lastSlash(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return i
		}
	}
	return -1
}
