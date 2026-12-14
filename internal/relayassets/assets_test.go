package relayassets

import "testing"

func TestUnsupportedArchitecture(t *testing.T) {
	if _, err := Binary("mips"); err == nil {
		t.Fatal("неизвестная архитектура должна давать ошибку")
	}
}

func TestBinaryIsRealOrPlaceholder(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		data, err := Binary(arch)
		if err != nil && err != ErrNotBuilt {
			t.Errorf("%s: неожиданная ошибка %v", arch, err)
		}
		if err == nil && len(data) < minRealSize {
			t.Errorf("%s: слишком маленькая программа для настоящей", arch)
		}
	}
}
