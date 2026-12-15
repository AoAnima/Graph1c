package main

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// загрузитьИконкуЛотка читает JPEG-иконку рядом с исполняемым файлом и
// возвращает её в формате ICO, который понимает системный лоток Windows.
// Если файл не найден или не декодируется, возвращается nil — тогда лоток
// просто будет без картинки, но меню продолжит работать.
func загрузитьИконкуЛотка() []byte {
	путьИсполняемого, ошибка := os.Executable()
	еслиОшибка := ошибка != nil
	_ = еслиОшибка
	кандидаты := []string{}
	if ошибка == nil {
		каталог := filepath.Dir(путьИсполняемого)
		кандидаты = append(кандидаты,
			filepath.Join(каталог, "icon.jpeg"),
			filepath.Join(каталог, "icon.jpg"),
			filepath.Join(каталог, "icon.ico"),
		)
	}
	кандидаты = append(кандидаты, filepath.Join("bin", "icon.jpeg"))
	for _, путь := range кандидаты {
		данные, ошибкаЧтения := os.ReadFile(путь)
		if ошибкаЧтения != nil {
			continue
		}
		// Уже готовый ICO — отдаём как есть.
		if bytes.HasPrefix(данные, []byte{0x00, 0x00, 0x01, 0x00}) {
			return данные
		}
		иконка, ошибкаКодирования := jpegВICO(данные)
		if ошибкаКодирования == nil {
			return иконка
		}
	}
	return nil
}

// jpegВICO декодирует JPEG, перекодирует в PNG и заворачивает в контейнер ICO.
// PNG внутри ICO поддерживается современным Windows и не требует сторонних
// библиотек для кодирования BMP-масок.
func jpegВICO(данные []byte) ([]byte, error) {
	картинка, _, ошибка := image.Decode(bytes.NewReader(данные))
	if ошибка != nil {
		return nil, ошибка
	}
	var буферPNG bytes.Buffer
	if ошибка := png.Encode(&буферPNG, картинка); ошибка != nil {
		return nil, ошибка
	}
	пнг := буферPNG.Bytes()

	границы := картинка.Bounds()
	ширина := границы.Dx()
	высота := границы.Dy()
	if ширина > 255 {
		ширина = 0 // 0 в ICO означает 256
	}
	if высота > 255 {
		высота = 0
	}

	// Заголовок ICO: зарезервировано, тип (1=icon), количество изображений.
	заголовок := make([]byte, 6)
	binary.LittleEndian.PutUint16(заголовок[0:2], 0)
	binary.LittleEndian.PutUint16(заголовок[2:4], 1)
	binary.LittleEndian.PutUint16(заголовок[4:6], 1)

	// Запись каталога: ширина, высота, палитра, резерв, planes, bitcount,
	// размер данных, смещение данных.
	запись := make([]byte, 16)
	запись[0] = byte(ширина)
	запись[1] = byte(высота)
	запись[2] = 0
	запись[3] = 0
	binary.LittleEndian.PutUint16(запись[4:6], 1)
	binary.LittleEndian.PutUint16(запись[6:8], 32)
	binary.LittleEndian.PutUint32(запись[8:12], uint32(len(пнг)))
	binary.LittleEndian.PutUint32(запись[12:16], uint32(len(заголовок)+len(запись)))

	результат := make([]byte, 0, len(заголовок)+len(запись)+len(пнг))
	результат = append(результат, заголовок...)
	результат = append(результат, запись...)
	результат = append(результат, пнг...)
	return результат, nil
}

// открытьВБраузере открывает адрес панели в браузере по умолчанию.
func открытьВБраузере(адрес string) error {
	if runtime.GOOS == "windows" {
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", адрес).Start()
	}
	return exec.Command("xdg-open", адрес).Start()
}
