package core

import (
	"testing"
	"time"
)

func TestParseMoney(t *testing.T) {
	ok := []struct {
		in   string
		want Money
	}{
		{"-42.01", -4201},
		{"1660", 166000},
		{"-986.3", -98630},
		{"$1,660.00", 166000},
		{"-$1,234.56", -123456},
		{"$-12.00", -1200},
		{"(12.34)", -1234},
		{"  12.5 ", 1250},
		{"+5", 500},
		{".5", 50},
		{"0", 0},
	}
	for _, tt := range ok {
		got, err := ParseMoney(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", tt.in, got, err, tt.want)
		}
	}
	for _, bad := range []string{"", "abc", "12.345", "1.2.3", "12.", "--5", "1e3", "12,34.5x"} {
		if _, err := ParseMoney(bad); err == nil {
			t.Errorf("ParseMoney(%q) should fail", bad)
		}
	}
}

func TestParseMoneyRoundTrip(t *testing.T) {
	for _, m := range []Money{0, 1, -1, 50, -98630, 166000, -123456789} {
		for _, s := range []string{m.BankString(), m.SheetString()} {
			got, err := ParseMoney(s)
			if err != nil || got != m {
				t.Errorf("round trip %d via %q = %d, %v", m, s, got, err)
			}
		}
	}
}

func TestNormalizeDescription(t *testing.T) {
	got := NormalizeDescription("  Deposit  ID number\t765432 ")
	if got != "DEPOSIT ID NUMBER 765432" {
		t.Errorf("got %q", got)
	}
}

func TestDedupeKey(t *testing.T) {
	d := time.Date(2026, 5, 14, 0, 0, 0, 0, time.UTC)
	a := DedupeKey("acct", d, -500, "CITY PARKING", 1)
	if a != DedupeKey("acct", d, -500, "CITY PARKING", 1) {
		t.Error("key not stable")
	}
	for _, other := range []string{
		DedupeKey("acct", d, -500, "CITY PARKING", 2),
		DedupeKey("acct2", d, -500, "CITY PARKING", 1),
		DedupeKey("acct", d.AddDate(0, 0, 1), -500, "CITY PARKING", 1),
		DedupeKey("acct", d, -501, "CITY PARKING", 1),
		DedupeKey("acct", d, -500, "CITY PARKING2", 1),
	} {
		if other == a {
			t.Error("distinct inputs produced the same key")
		}
	}
}
