package librus

import "testing"

func TestComparePL(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"a", "a", 0},
		{"ą", "b", -1},
		{"z", "ź", -1},
		{"ź", "z", 1},
		{"Łódź", "Lublin", 1},
		{"", "a", -1},
	} {
		if got := ComparePL(tc.a, tc.b); got != tc.want {
			t.Errorf("ComparePL(%q, %q) = %d; want %d", tc.a, tc.b, got, tc.want)
		}
		if got := ComparePL(tc.b, tc.a); got != -tc.want {
			t.Errorf("ComparePL(%q, %q) = %d; want %d", tc.b, tc.a, got, -tc.want)
		}
	}
}
