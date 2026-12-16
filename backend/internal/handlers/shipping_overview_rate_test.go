package handlers

import "testing"

func TestCancelledReturnedRate(t *testing.T) {
	cases := []struct {
		completed, cancelled int
		want                 float64
	}{
		{900, 100, 10},
		{0, 0, 0},
		{5, 0, 0},
		{0, 3, 100},
		{2, 1, 33.33},
		{1, 2, 66.67},
	}
	for _, c := range cases {
		if got := cancelledReturnedRate(c.completed, c.cancelled); got != c.want {
			t.Errorf("rate(%d,%d) = %v, want %v", c.completed, c.cancelled, got, c.want)
		}
	}
}
