package clip

import "testing"

func TestClipKeepsWholeCharacters(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{name: "prefix fits", got: Prefix("né", 3), want: "né"},
		{name: "prefix splits a character", got: Prefix("né", 2), want: "n"},
		{name: "prefix without room", got: Prefix("né", -1), want: ""},
		{name: "suffix fits", got: Suffix("én", 3), want: "én"},
		{name: "suffix splits a character", got: Suffix("én", 2), want: "n"},
		{name: "suffix without room", got: Suffix("én", 0), want: ""},
		{name: "single line fits", got: SingleLine(" a\n\tb\x00c ", 5), want: "a b c"},
		{name: "single line is cut", got: SingleLine("ééééé", 8), want: "éé..."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.got != test.want {
				t.Fatalf("got %q, want %q", test.got, test.want)
			}
		})
	}
}
