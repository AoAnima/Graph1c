package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

const имяСертификата = "cert.pem"
const имяКлюча = "key.pem"

// обеспечитьСертификат возвращает пути к PEM-сертификату и ключу.
// Если файлов нет (или сертификат скоро истекает), генерирует самоподписанный
// сертификат с SAN для localhost, имени машины, loopback и локальных IP.
func обеспечитьСертификат(каталог string) (string, string, error) {
	if ошибка := os.MkdirAll(каталог, 0o755); ошибка != nil {
		return "", "", fmt.Errorf("каталог TLS %s: %w", каталог, ошибка)
	}
	путьСерт := filepath.Join(каталог, имяСертификата)
	путьКлюч := filepath.Join(каталог, имяКлюча)
	if действителен(путьСерт, путьКлюч) {
		return путьСерт, путьКлюч, nil
	}
	if ошибка := сгенерироватьСертификат(путьСерт, путьКлюч); ошибка != nil {
		return "", "", ошибка
	}
	return путьСерт, путьКлюч, nil
}

func действителен(путьСерт, путьКлюч string) bool {
	if _, ошибка := os.Stat(путьКлюч); ошибка != nil {
		return false
	}
	данные, ошибка := os.ReadFile(путьСерт)
	if ошибка != nil {
		return false
	}
	блок, _ := pem.Decode(данные)
	if блок == nil {
		return false
	}
	серт, ошибка := x509.ParseCertificate(блок.Bytes)
	if ошибка != nil {
		return false
	}
	// Перегенерируем заранее, а не в день истечения.
	return time.Now().Add(30 * 24 * time.Hour).Before(серт.NotAfter)
}

func сгенерироватьСертификат(путьСерт, путьКлюч string) error {
	ключ, ошибка := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if ошибка != nil {
		return fmt.Errorf("ключ TLS: %w", ошибка)
	}
	серийный, ошибка := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if ошибка != nil {
		return fmt.Errorf("серийный номер сертификата: %w", ошибка)
	}
	сейчас := time.Now()
	хосты, адреса := именаСертификата()
	шаблон := &x509.Certificate{
		SerialNumber: серийный,
		Subject: pkix.Name{
			CommonName:   "Graph1c",
			Organization: []string{"Graph1c"},
		},
		NotBefore:             сейчас.Add(-time.Hour),
		NotAfter:              сейчас.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              хосты,
		IPAddresses:           адреса,
	}
	производный, ошибка := x509.CreateCertificate(rand.Reader, шаблон, шаблон, &ключ.PublicKey, ключ)
	if ошибка != nil {
		return fmt.Errorf("сертификат TLS: %w", ошибка)
	}
	ключDER, ошибка := x509.MarshalECPrivateKey(ключ)
	if ошибка != nil {
		return fmt.Errorf("сериализация ключа TLS: %w", ошибка)
	}
	сертPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: производный})
	ключPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ключDER})
	if ошибка := записатьФайл(путьКлюч, ключPEM, 0o600); ошибка != nil {
		return fmt.Errorf("запись ключа TLS: %w", ошибка)
	}
	if ошибка := записатьФайл(путьСерт, сертPEM, 0o644); ошибка != nil {
		return fmt.Errorf("запись сертификата TLS: %w", ошибка)
	}
	return nil
}

func именаСертификата() ([]string, []net.IP) {
	хосты := []string{"localhost"}
	уникальныеХосты := map[string]bool{"localhost": true}
	if имя, ошибка := os.Hostname(); ошибка == nil && имя != "" && !уникальныеХосты[имя] {
		хосты = append(хосты, имя)
		уникальныеХосты[имя] = true
	}
	адреса := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	уникальныеАдреса := map[string]bool{
		net.ParseIP("127.0.0.1").String(): true,
		net.ParseIP("::1").String():       true,
	}
	if интерфейсы, ошибка := net.Interfaces(); ошибка == nil {
		for _, интерфейс := range интерфейсы {
			адресаИнтерфейса, ошибка := интерфейс.Addrs()
			if ошибка != nil {
				continue
			}
			for _, адрес := range адресаИнтерфейса {
				var ip net.IP
				switch значение := адрес.(type) {
				case *net.IPNet:
					ip = значение.IP
				case *net.IPAddr:
					ip = значение.IP
				}
				if ip == nil || ip.IsUnspecified() {
					continue
				}
				ключ := ip.String()
				if уникальныеАдреса[ключ] {
					continue
				}
				уникальныеАдреса[ключ] = true
				адреса = append(адреса, ip)
			}
		}
	}
	return хосты, адреса
}

func записатьФайл(путь string, данные []byte, права os.FileMode) error {
	временный := путь + ".tmp"
	if ошибка := os.WriteFile(временный, данные, права); ошибка != nil {
		return ошибка
	}
	if ошибка := os.Rename(временный, путь); ошибка != nil {
		_ = os.Remove(временный)
		return ошибка
	}
	return nil
}

// адресДляБраузера заменяет wildcard-адрес прослушивания на loopback,
// иначе браузер по адресу http://0.0.0.0:8099 не откроет панель.
func адресДляБраузера(адрес string) string {
	хост, порт, ошибка := net.SplitHostPort(адрес)
	if ошибка != nil {
		return адрес
	}
	if хост == "" || хост == "0.0.0.0" || хост == "::" {
		return net.JoinHostPort("127.0.0.1", порт)
	}
	return адрес
}
