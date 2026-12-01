//go:build windows

package main

import "testing"

func TestShouldCheckUpdate(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"frekwencja"}, true},
		{[]string{"login"}, true},
		{[]string{"--version"}, true},
		{[]string{"help"}, false},
		{[]string{"-h"}, false},
		{[]string{"--help"}, false},
		{[]string{"uninstall"}, false},
		{[]string{"uninstall", "--yes"}, false},
	}
	for _, c := range cases {
		if got := shouldCheckUpdate(c.args); got != c.want {
			t.Errorf("shouldCheckUpdate(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}
