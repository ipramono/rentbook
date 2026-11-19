package core

import "testing"

func TestMoneyFormatting(t *testing.T) {
	tests := []struct {
		in    Money
		bank  string
		sheet string
	}{
		{0, "0", "$0.00"},
		{-28500, "-285", "-$285.00"},
		{-98630, "-986.3", "-$986.30"},
		{-4201, "-42.01", "-$42.01"},
		{166000, "1660", "$1,660.00"},
		{5, "0.05", "$0.05"},
		{-50, "-0.5", "-$0.50"},
		{123456789, "1234567.89", "$1,234,567.89"},
		{-100000, "-1000", "-$1,000.00"},
	}
	for _, tt := range tests {
		if got := tt.in.BankString(); got != tt.bank {
			t.Errorf("Money(%d).BankString() = %q, want %q", tt.in, got, tt.bank)
		}
		if got := tt.in.SheetString(); got != tt.sheet {
			t.Errorf("Money(%d).SheetString() = %q, want %q", tt.in, got, tt.sheet)
		}
	}
}
