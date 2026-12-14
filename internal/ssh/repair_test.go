package ssh

import (
	"strings"
	"testing"
)

func TestRepairScriptFillsValues(t *testing.T) {
	s, err := repairScript("awg0", 51822)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"iptables -I FORWARD 1 -i awg0 -o awg0 -j ACCEPT",
		"ufw route allow in on awg0 out on awg0",
		"iptables -I INPUT 1 -i awg0 -p tcp --dport 51822 -j ACCEPT",
		"awg show awg0", "net.ipv4.ip_forward=1",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("в сценарии нет %q", want)
		}
	}
	if strings.Contains(s, "{{") {
		t.Error("остались неподставленные значения")
	}
}

func TestRepairScriptRejectsBadInput(t *testing.T) {
	for _, iface := range []string{"awg0; reboot", "$(id)", "", "a b", strings.Repeat("x", 16)} {
		if _, err := repairScript(iface, 51822); err == nil {
			t.Errorf("интерфейс %q должен отвергаться", iface)
		}
	}
	for _, port := range []int{0, 22, 70000} {
		if _, err := repairScript("awg0", port); err == nil {
			t.Errorf("порт %d должен отвергаться", port)
		}
	}
}
