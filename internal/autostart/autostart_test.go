package autostart

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func decode(t *testing.T, b []byte) string {
	t.Helper()
	if len(b) < 2 || b[0] != 0xFF || b[1] != 0xFE {
		t.Fatal("файл задачи должен начинаться с метки UTF-16 (BOM)")
	}
	u := make([]uint16, (len(b)-2)/2)
	for i := range u {
		u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
	}
	return string(utf16.Decode(u))
}

func TestTaskXMLContent(t *testing.T) {
	doc := decode(t, buildTaskXML(`C:\Program Files\Wisp & Co\wisp.exe`, BackgroundArg, "S-1-5-21-111-222-333-1001"))

	for _, want := range []string{
		`<RunLevel>LeastPrivilege</RunLevel>`,
		`<Arguments>--background</Arguments>`,
		`<UserId>S-1-5-21-111-222-333-1001</UserId>`,
		`<LogonTrigger>`,
		`<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>`,
		`Wisp &amp; Co`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("в описании задачи нет %q", want)
		}
	}
	if strings.Contains(doc, `Wisp & Co`) {
		t.Error("амперсанд в пути должен быть экранирован, иначе XML сломается")
	}
}
