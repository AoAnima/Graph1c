package hbk

import (
	"archive/zip"
	"bytes"
	"testing"
)

// записьАрхива — имя и содержимое одного документа для тестового zip.
type записьАрхива struct {
	имя        string
	содержимое string
}

// собратьZip собирает zip в памяти и возвращает готовый reader.
func собратьZip(t *testing.T, записи []записьАрхива) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	писатель := zip.NewWriter(&buf)
	for _, з := range записи {
		файл, err := писатель.CreateHeader(&zip.FileHeader{Name: з.имя, Method: zip.Store})
		if err != nil {
			t.Fatalf("создание %s: %v", з.имя, err)
		}
		if _, err := файл.Write([]byte(з.содержимое)); err != nil {
			t.Fatalf("запись %s: %v", з.имя, err)
		}
	}
	if err := писатель.Close(); err != nil {
		t.Fatalf("закрытие zip: %v", err)
	}
	reader, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	return reader
}

// новыйФайлИзАрхива собирает File так же, как New после разбора контейнера:
// с индексом имён. Отдельная функция нужна тестам, чтобы не писать .hbk.
func новыйФайлИзАрхива(zr *zip.Reader) *File {
	fl := &File{zr: zr}
	fl.индекс = собратьИндекс(zr)
	return fl
}

// TestОткрытьПервыйДубликат закрывает P-01: при одинаковых именах документов
// карта обязана вернуть первое вхождение — ровно так вёл себя прежний
// линейный поиск. Менять это поведение нельзя: имена в архивах повторяются.
func TestОткрытьПервыйДубликат(t *testing.T) {
	zr := собратьZip(t, []записьАрхива{
		{имя: "doc.html", содержимое: "первый"},
		{имя: "doc.html", содержимое: "второй"},
		{имя: "other.html", содержимое: "другой"},
	})
	fl := новыйФайлИзАрхива(zr)

	данные, err := fl.Open("doc.html")
	if err != nil {
		t.Fatal(err)
	}
	if string(данные) != "первый" {
		t.Fatalf("вернулся %q, ждали первое вхождение", данные)
	}
	if _, err := fl.Open("нет-такого.html"); err == nil {
		t.Fatal("отсутствующий документ не дал ошибку")
	}
}
