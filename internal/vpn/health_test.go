package vpn

import (
	"testing"
	"time"
)

func TestParseLastHandshake(t *testing.T) {
	sample := "private_key=aa\nlisten_port=0\npublic_key=bb\nlast_handshake_time_sec=1700000000\nlast_handshake_time_nsec=5\ntx_bytes=10\nrx_bytes=20\n"
	got, ok := parseLastHandshake(sample)
	if !ok || got.Unix() != 1700000000 {
		t.Fatalf("получили %v %v", got, ok)
	}
	if _, ok := parseLastHandshake("last_handshake_time_sec=0\n"); ok {
		t.Error("нулевое время означает «рукопожатия ещё не было»")
	}
	if _, ok := parseLastHandshake("tx_bytes=1\n"); ok {
		t.Error("без строки о рукопожатии результата быть не должно")
	}
	if _, ok := parseLastHandshake("last_handshake_time_sec=мусор\n"); ok {
		t.Error("мусор вместо числа не должен приниматься")
	}
}

func TestEvaluateHealth(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name        string
		connectedAt time.Time
		last        time.Time
		has         bool
		want        Health
	}{
		{"только что поднялся, ждём первое рукопожатие", now.Add(-10 * time.Second), time.Time{}, false, HealthConnecting},
		{"рукопожатия нет слишком долго", now.Add(-2 * time.Minute), time.Time{}, false, HealthLost},
		{"недавнее рукопожатие", now.Add(-1 * time.Hour), now.Add(-30 * time.Second), true, HealthOK},
		{"рукопожатие на границе срока", now.Add(-1 * time.Hour), now.Add(-StaleAfter + time.Second), true, HealthOK},
		{"старое рукопожатие: связь потеряна", now.Add(-1 * time.Hour), now.Add(-StaleAfter - time.Second), true, HealthLost},
		{"часы ушли назад", now.Add(-1 * time.Hour), now.Add(5 * time.Second), true, HealthOK},
	}
	for _, c := range cases {
		got, age := EvaluateHealth(now, c.connectedAt, c.last, c.has)
		if got != c.want {
			t.Errorf("%s: получили %q, ожидали %q", c.name, got, c.want)
		}
		if age < 0 {
			t.Errorf("%s: возраст не может быть отрицательным (%v)", c.name, age)
		}
	}
}

func TestParseStatsReadsBothSignals(t *testing.T) {
	sample := "public_key=aa\nrx_bytes=100\ntx_bytes=5\nlast_handshake_time_sec=1700000000\npublic_key=bb\nrx_bytes=50\n"
	st := ParseStats(sample)
	if !st.HasHandshake || st.Handshake.Unix() != 1700000000 {
		t.Errorf("рукопожатие: %+v", st)
	}
	if st.TxBytes != 5 {
		t.Errorf("отправлено байт: ожидали 5, получили %d", st.TxBytes)
	}
	if !st.HasRx || st.RxBytes != 150 {
		t.Errorf("принято байт: ожидали 150, получили %+v", st)
	}
	empty := ParseStats("listen_port=0\n")
	if empty.HasHandshake || empty.HasRx {
		t.Errorf("без нужных строк сигналов быть не должно: %+v", empty)
	}
}
