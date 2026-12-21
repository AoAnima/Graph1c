package web

import (
	"encoding/hex"
	"testing"
)

func TestPBKDF2SHA256Вектор(t *testing.T) {
	получено := hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), 1, 32))
	ожидание := "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"
	if получено != ожидание {
		t.Fatalf("PBKDF2 = %s, ожидалось %s", получено, ожидание)
	}
}

func TestПроверитьПароль(t *testing.T) {
	соль := []byte("0123456789abcdef")
	хеш := pbkdf2SHA256([]byte("P@sS"), соль, 1000, 32)
	запись := записьАдмина{
		Логин:    "admin",
		Хеш:      hex.EncodeToString(хеш),
		Соль:     hex.EncodeToString(соль),
		Итерации: 1000,
	}
	if !проверитьПароль(запись, "P@sS") {
		t.Fatal("верный пароль отклонён")
	}
	if проверитьПароль(запись, "неверный") {
		t.Fatal("неверный пароль принят")
	}
	запись.Соль = "не hex"
	if проверитьПароль(запись, "P@sS") {
		t.Fatal("битая соль должна отклонять вход")
	}
}
