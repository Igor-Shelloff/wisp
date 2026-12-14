package token

import (
	"strings"
	"testing"

	"wisp/internal/wgconfig"
)

func sampleConfig() *wgconfig.ClientConfig {
	return &wgconfig.ClientConfig{
		PrivateKey:      "cHJpdmF0ZQ==",
		ServerPublicKey: "cHVibGlj",
		Endpoint:        "203.0.113.10:39743",
		Address:         "10.9.9.5/32",
		PeerName:        "Анна",
	}
}

func TestRoundTripWithoutPIN(t *testing.T) {
	tok, err := Encode(sampleConfig(), "")
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.HasPrefix(tok, "WISPv1:") {
		t.Fatalf("токен должен начинаться с WISPv1:, получили %q", tok[:10])
	}
	cfg, err := Decode(tok, "")
	if err != nil || cfg.PeerName != "Анна" || cfg.Endpoint != "203.0.113.10:39743" {
		t.Fatalf("decode: %+v %v", cfg, err)
	}
}

func TestRoundTripWithPIN(t *testing.T) {
	tok, err := Encode(sampleConfig(), "1234")
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if _, err := Decode(tok, ""); err == nil {
		t.Fatal("без PIN токен не должен открываться")
	}
	if _, err := Decode(tok, "0000"); err == nil {
		t.Fatal("с неверным PIN токен не должен открываться")
	}
	cfg, err := Decode(tok, "1234")
	if err != nil || cfg.PrivateKey != "cHJpdmF0ZQ==" {
		t.Fatalf("decode: %+v %v", cfg, err)
	}
}

func TestTokenTolerantToWhitespace(t *testing.T) {
	tok, _ := Encode(sampleConfig(), "")
	messy := "  " + tok[:20] + "\r\n " + tok[20:] + "\n"
	if _, err := Decode(messy, ""); err != nil {
		t.Fatalf("пробелы и переносы строк должны игнорироваться: %v", err)
	}
}

func TestRejectsOldPrefixAndGarbage(t *testing.T) {
	tok, _ := Encode(sampleConfig(), "")
	old := "PDROPv1:" + strings.TrimPrefix(tok, "WISPv1:")
	for _, bad := range []string{old, "hello", "WISPv1:!!!", "WISPv1:e30="} {
		if _, err := Decode(bad, ""); err == nil {
			t.Errorf("токен %q должен быть отвергнут", bad)
		}
	}
}

func TestRejectsIncompleteConfig(t *testing.T) {
	cfg := sampleConfig()
	cfg.Endpoint = ""
	if _, err := Encode(cfg, ""); err == nil {
		t.Fatal("конфиг без Endpoint не должен кодироваться")
	}
}
