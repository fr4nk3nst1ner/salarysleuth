package main

import "testing"

func TestLowestPay(t *testing.T) {
	for pay, want := range map[string]float64{"$165,400 - $285,000": 165400, "$40.50 - $60/hr": 84240, "CA$90,000": 90000, "Not Available": 0} {
		if got := lowestPay(pay); got != want {
			t.Errorf("%s: got %v, want %v", pay, got, want)
		}
	}
}
