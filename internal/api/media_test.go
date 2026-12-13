package api

import "testing"

func TestCompactMediaFields(t *testing.T) {
	tests := []struct {
		value string
		want  string
	}{
		{value: `application/json; ;charset=utf-8;;`, want: `application/json;charset=utf-8`},
		{value: `text/plain;title="a;;b,,c";, ,application/problem+json;`, want: `text/plain;title="a;;b,,c",application/problem+json`},
		{value: `text/plain;title="a\";;,b";;q=0.7`, want: `text/plain;title="a\";;,b";q=0.7`},
	}
	for _, test := range tests {
		if got := compactMediaFields(test.value); got != test.want {
			t.Errorf("compactMediaFields(%q) = %q, want %q", test.value, got, test.want)
		}
	}
}
