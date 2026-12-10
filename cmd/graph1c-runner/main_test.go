package main

import (
	"net/http"
	"testing"
	"time"
)

func TestНовыйСерверОграничиваетЧтение(t *testing.T) {
	сервер := новыйСервер("127.0.0.1:0", http.NotFoundHandler())
	if сервер.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %s, ожидалось 10s", сервер.ReadHeaderTimeout)
	}
	if сервер.ReadTimeout != 60*time.Second {
		t.Errorf("ReadTimeout = %s, ожидалось 60s", сервер.ReadTimeout)
	}
	if сервер.IdleTimeout != 120*time.Second {
		t.Errorf("IdleTimeout = %s, ожидалось 120s", сервер.IdleTimeout)
	}
	// Долгий MCP-вызов не должен обрываться таймаутом записи.
	if сервер.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %s, ожидалось 0 (не задан)", сервер.WriteTimeout)
	}
}
