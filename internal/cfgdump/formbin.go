package cfgdump

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

const (
	formContainerEndMarker  = 0x7FFFFFFF
	formContainerHeaderSize = 16
	formContainerTocBlock   = 0x200
)

type formBlockHeader struct {
	docSize      int
	currentSize  int
	nextOffset   int
	payloadStart int
}

func readFormBlockHeader(data []byte, off int) (formBlockHeader, error) {
	var h formBlockHeader
	if off < 0 || off+2 > len(data) {
		return h, fmt.Errorf("смещение %d вне файла (%d байт)", off, len(data))
	}
	if data[off] != '\r' || data[off+1] != '\n' {
		return h, fmt.Errorf("в смещении %d ожидался CRLF", off)
	}
	end := bytes.Index(data[off+2:], []byte("\r\n"))
	if end < 0 {
		return h, fmt.Errorf("в смещении %d нет завершающего CRLF", off)
	}
	fields := bytes.Fields(data[off+2 : off+2+end])
	if len(fields) != 3 {
		return h, fmt.Errorf("в заголовке блока %d ожидалось 3 числа, получено %d", off, len(fields))
	}
	var vals [3]int
	for i, f := range fields {
		var v uint64
		if _, err := fmt.Sscanf(string(f), "%x", &v); err != nil {
			return h, fmt.Errorf("не число %q в заголовке блока %d", f, off)
		}
		vals[i] = int(v)
	}
	h.docSize = vals[0]
	h.currentSize = vals[1]
	h.nextOffset = vals[2]
	h.payloadStart = off + 2 + end + 2
	if h.payloadStart+h.currentSize > len(data) {
		return h, fmt.Errorf("блок по смещению %d выходит за конец файла", off)
	}
	return h, nil
}

func readFormDocument(data []byte, off int) ([]byte, error) {
	var chunks bytes.Buffer
	total := -1
	cur := off
	for {
		h, err := readFormBlockHeader(data, cur)
		if err != nil {
			return nil, err
		}
		if total < 0 {
			total = h.docSize
		}
		chunks.Write(data[h.payloadStart : h.payloadStart+h.currentSize])
		if h.nextOffset == formContainerEndMarker {
			break
		}
		if h.nextOffset <= cur {
			return nil, fmt.Errorf("цикл в цепочке блоков по смещению %d", cur)
		}
		cur = h.nextOffset
	}
	if total < 0 || total > chunks.Len() {
		return nil, fmt.Errorf("размер документа %d больше собранного %d", total, chunks.Len())
	}
	return chunks.Bytes()[:total], nil
}

func decodeFormUTF16Name(raw []byte) string {
	if len(raw)%2 != 0 {
		raw = raw[:len(raw)-1]
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

// распаковатьФормуИзBin извлекает поток «form» из контейнера обычной формы Form.bin.
func распаковатьФормуИзBin(data []byte) ([]byte, error) {
	return РаспаковатьПотокИзBin(data, "form")
}

// РаспаковатьПотокИзBin извлекает указанный поток ("form" или "module") из контейнера Form.bin.
func РаспаковатьПотокИзBin(data []byte, targetName string) ([]byte, error) {
	if len(data) < formContainerHeaderSize+formContainerTocBlock {
		return nil, fmt.Errorf("Form.bin слишком мал: %d байт", len(data))
	}
	toc, err := readFormDocument(data, formContainerHeaderSize)
	if err != nil {
		return nil, fmt.Errorf("оглавление Form.bin: %w", err)
	}
	if len(toc)%12 != 0 {
		return nil, fmt.Errorf("некорректная длина оглавления Form.bin: %d", len(toc))
	}
	for i := 0; i < len(toc); i += 12 {
		hdrOff := int(binary.LittleEndian.Uint32(toc[i : i+4]))
		dataOff := int(binary.LittleEndian.Uint32(toc[i+4 : i+8]))
		if hdrOff == formContainerEndMarker || dataOff == formContainerEndMarker {
			continue
		}
		metaDoc, err := readFormDocument(data, hdrOff)
		if err != nil || len(metaDoc) < 20 {
			continue
		}
		name := decodeFormUTF16Name(metaDoc[20:])
		if name == targetName {
			return readFormDocument(data, dataOff)
		}
	}
	return nil, fmt.Errorf("в Form.bin не найден поток %s", targetName)
}

// ПрочитатьИсходникМодуля читает текст BSL из файла .bsl или из потока «module» внутри Form.bin.
func ПрочитатьИсходникМодуля(file string) (string, error) {
	данные, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(filepath.Base(file), "Form.bin") {
		поток, err := РаспаковатьПотокИзBin(данные, "module")
		if err != nil {
			// В части Form.bin модуль может отсутствовать (форма без модуля) — не ошибка чтения.
			return "", nil
		}
		данные = поток
	}
	// Снимаем UTF-8 BOM, если он присутствует.
	текст := strings.TrimPrefix(string(данные), "\uFEFF")
	return текст, nil
}
