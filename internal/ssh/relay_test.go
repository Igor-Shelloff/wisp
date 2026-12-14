package ssh

import (
	"strings"
	"testing"
)

const goodSHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func TestRelayScriptFillsValues(t *testing.T) {
	s, err := relayScript(goodSHA, "10.9.9.1", 51822, "awg0")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--listen 10.9.9.1:51822", goodSHA + "  ./relay.bin",
		"ufw allow in on awg0 to any port 51822 proto tcp",
		"iptables -I INPUT 1 -i awg0 -p tcp --dport 51822 -j ACCEPT",
		"NoNewPrivileges=true", "User=wisp-relay", "echo RELAY_OK",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("в сценарии нет %q", want)
		}
	}
	if strings.Contains(s, "{{") {
		t.Error("в сценарии остались неподставленные значения")
	}
}

func TestRelayScriptRejectsInjection(t *testing.T) {
	bad := []struct {
		name, sha, ip string
		port          int
		iface         string
	}{
		{"адрес с командой", goodSHA, "10.9.9.1; rm -rf /", 51822, "awg0"},
		{"имя узла вместо адреса", goodSHA, "example.com", 51822, "awg0"},
		{"IPv6", goodSHA, "fd00::1", 51822, "awg0"},
		{"интерфейс с командой", goodSHA, "10.9.9.1", 51822, "awg0; reboot"},
		{"интерфейс с подстановкой", goodSHA, "10.9.9.1", 51822, "$(id)"},
		{"слишком длинный интерфейс", goodSHA, "10.9.9.1", 51822, strings.Repeat("a", 16)},
		{"контрольная сумма с мусором", "zz" + goodSHA[2:], "10.9.9.1", 51822, "awg0"},
		{"системный порт", goodSHA, "10.9.9.1", 22, "awg0"},
		{"порт вне диапазона", goodSHA, "10.9.9.1", 70000, "awg0"},
	}
	for _, c := range bad {
		if _, err := relayScript(c.sha, c.ip, c.port, c.iface); err == nil {
			t.Errorf("%s: значения должны отвергаться", c.name)
		}
	}
}

func TestGunzipAllRejectsGarbage(t *testing.T) {
	if _, err := gunzipAll([]byte("это не gzip")); err == nil {
		t.Fatal("повреждённые данные должны давать ошибку")
	}
}
