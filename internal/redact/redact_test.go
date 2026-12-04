package redact

import (
	"strings"
	"testing"

	"github.com/ipramono/rentbook/internal/core"
)

func TestDescription(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Zelle payment from JANE ROE ZJVQSM88UBMS", "ZELLE PAYMENT FROM <PERSON> <REF>"},
		{"Zelle payment to SAM HELPER 11122233344", "ZELLE PAYMENT TO <PERSON> <NUM>"},
		{"Zelle payment to BRIGHTSPARK HVAC&APPLIANCE REPAIR LLC 44433322211", "ZELLE PAYMENT TO BRIGHTSPARK HVAC&APPLIANCE REPAIR LLC <NUM>"},
		{"Zelle payment from ALEX SAMPLE", "ZELLE PAYMENT FROM <PERSON>"},
		{"ORIG CO NAME:FAKEBANK MORTGAGE ORIG ID:4028921186 DESC DATE:091026 CO ENTRY DESCR:PAYMENTS SEC:WEB TRACE#:617493743629014 EED:260910 IND ID:T249WH7ATM IND NAME:DEMO PARTNER",
			"ORIG CO NAME:FAKEBANK MORTGAGE ORIG ID:<ID> DESC DATE:<ID> CO ENTRY DESCR:PAYMENTS SEC:WEB TRACE#:<ID> EED:<ID> IND ID:<ID> IND NAME:<NAME>"},
		{"ORIG CO NAME:SPINCYCLE LAUNDRY ORIG ID:5550001111 IND NAME:SOME PERSON LLC... TRN: 12345TC", "ORIG CO NAME:SPINCYCLE LAUNDRY ORIG ID:<ID> IND NAME:<NAME> TRN: <REF>"},
		{"Online Transfer to CHK ...0101 transaction#: 66655544433 02/09", "ONLINE TRANSFER TO CHK ...<NUM> TRANSACTION#: <NUM> 02/09"},
		{"Payment to Chase card ending in 0202 09/15", "PAYMENT TO CHASE CARD ENDING IN <NUM> 09/15"},
		{"HARDWARE DEPOT #3MV4", "HARDWARE DEPOT #3MV4"}, // short code kept: not identifying
		{"AMAZON PRIME*AB12CD", "AMAZON PRIME*<REF>"},
		{"CITY LIGHT & POWER", "CITY LIGHT & POWER"},
	}
	for _, tt := range tests {
		if got := Description(core.NormalizeDescription(tt.in)); got != tt.want {
			t.Errorf("Description(%q)\n got  %q\n want %q", tt.in, got, tt.want)
		}
	}
}

func TestNoLongDigitRunsSurvive(t *testing.T) {
	for _, in := range []string{
		"Zelle payment to HANDY LLC 12345678",
		"CHECK 1043",
		"DEPOSIT ID NUMBER 765432",
		"Personal Checking BOA ####0000",
		"ORIG CO NAME:X ORIG ID:9 IND ID:R1795493 IND NAME:Y",
	} {
		out := Description(core.NormalizeDescription(in))
		if digitsRe.MatchString(out) {
			t.Errorf("%q -> %q still has a 4+ digit run", in, out)
		}
	}
}

func TestDenyList(t *testing.T) {
	d, err := ParseDenyList(strings.NewReader("# comment\n\nZanzibar  Fakename\n000099998888\nNonexistent Ave\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Len() != 3 {
		t.Fatalf("entries = %d", d.Len())
	}
	if n, hit := d.Hit("paid zanzibar fakename for repairs"); !hit || n != 3 { // file line 3
		t.Errorf("hit = %d %v", n, hit)
	}
	if _, hit := d.Hit("123 NONEXISTENT   AVE repair"); !hit {
		t.Error("whitespace/case should not hide a hit")
	}
	if _, hit := d.Hit("ZELLE PAYMENT FROM <PERSON> <REF>"); hit {
		t.Error("clean text should pass")
	}
	// The guard catches what pattern redaction misses: a name inside a
	// business-looking Zelle payee is kept by Description, then blocked here.
	out := Description(core.NormalizeDescription("Zelle payment to ZANZIBAR FAKENAME REPAIR LLC 123456"))
	if _, hit := d.Hit(out); !hit {
		t.Errorf("deny-list should catch %q", out)
	}
}

func TestBillPayAndIndIDRedaction(t *testing.T) {
	for in, want := range map[string]string{
		"Online Payment 30920156 To Jane Roe 10/27":            "ONLINE PAYMENT <NUM> TO <PERSON> 10/27",
		"Online Payment 30920156 To Alarm Safety, Inc 09/12":   "ONLINE PAYMENT <NUM> TO ALARM SAFETY, INC 09/12",
		"Online Payment 1 To Pat Example":                      "ONLINE PAYMENT 1 TO <PERSON>",
		"ORIG CO NAME:X IND ID:R123 SOME OWNER LLC IND NAME:Y": "ORIG CO NAME:X IND ID:<ID> IND NAME:<NAME>",
	} {
		if got := Description(core.NormalizeDescription(in)); got != want {
			t.Errorf("Description(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}

func TestMask(t *testing.T) {
	d, _ := ParseDenyList(strings.NewReader("Zanzibar Fakename\nAcme Holdings\n"))
	got := d.Mask("ZELLE PAYMENT FROM ZANZIBAR  FAKENAME LLC and acme holdings too")
	if got != "ZELLE PAYMENT FROM <PRIVATE> LLC and <PRIVATE> too" {
		t.Errorf("Mask = %q", got)
	}
	if _, hit := d.Hit(got); hit {
		t.Error("masked text must pass the guard")
	}
}
