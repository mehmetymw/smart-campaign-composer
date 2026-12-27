package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// Money is an amount in kuruş. In JSON it is a number in TL, such as 1250.5.
type Money int64

// moneyFormat stops below one billion TL. Three decimals are refused because "1.000" may be
// meant as a thousand.
var moneyFormat = regexp.MustCompile(`^([0-9]{1,9})(?:\.([0-9]{1,2}))?$`)

func (m *Money) UnmarshalJSON(raw []byte) error {
	parts := moneyFormat.FindSubmatch(raw)
	if parts == nil {
		return errors.New("an amount must be a number in TL from 0 to 999999999.99 with at most two decimals")
	}
	// "5" after the decimal point is 50 kuruş.
	kurus := (string(parts[2]) + "00")[:2]
	value, err := strconv.ParseInt(string(parts[1])+kurus, 10, 64)
	*m = Money(value)
	return err
}

func (m Money) MarshalJSON() ([]byte, error) {
	return fmt.Appendf(nil, "%d.%02d", m/100, m%100), nil
}
