package render

import "testing"

func TestSchoolText(t *testing.T) {
	input := "\t Zażółć\x00\x1b\x7f\u009b\u009d\r\n\u00a0gęślą\u0085\u2028jaźń \n"
	if got, want := schoolText(input), "Zażółć gęślą jaźń"; got != want {
		t.Errorf("schoolText = %q, want %q", got, want)
	}
}
