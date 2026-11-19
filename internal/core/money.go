// Package core holds domain types shared by every rentbook package.
// It must not depend on the CLI, HTTP, storage drivers, or the AI client.
package core

import (
	"strconv"
	"strings"
)

// Money is an amount in cents. Money out is negative. Never use floats for money.
type Money int64

// Cents returns the amount in cents.
func (m Money) Cents() int64 { return int64(m) }

// BankString formats the amount the way bank exports do: a plain decimal with
// trailing zero cents trimmed ("-285", "-986.3", "-42.01", "1660").
func (m Money) BankString() string {
	c := int64(m)
	sign := ""
	if c < 0 {
		sign = "-"
		c = -c
	}
	whole, frac := c/100, c%100
	s := sign + strconv.FormatInt(whole, 10)
	switch {
	case frac == 0:
		return s
	case frac%10 == 0:
		return s + "." + strconv.FormatInt(frac/10, 10)
	default:
		return s + "." + leftPad2(frac)
	}
}

// SheetString formats the amount the way the owner's Google Sheet shows it:
// "-$1,234.56" or "$1,660.00".
func (m Money) SheetString() string {
	c := int64(m)
	sign := ""
	if c < 0 {
		sign = "-"
		c = -c
	}
	return sign + "$" + groupThousands(strconv.FormatInt(c/100, 10)) + "." + leftPad2(c%100)
}

func leftPad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

func groupThousands(digits string) string {
	if len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	head := len(digits) % 3
	if head > 0 {
		b.WriteString(digits[:head])
	}
	for i := head; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}
