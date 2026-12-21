package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestWritesAUsersLine(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"dispo"}, strings.NewReader("long-enough-password\n"), &out); err != nil {
		t.Fatal(err)
	}
	line := out.String()
	if !strings.HasPrefix(line, "dispo:$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(line, "long-enough") {
		t.Fatalf("line = %q", line)
	}
}

func TestRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		input string
	}{
		"no name":        {nil, "long-enough-password"},
		"bad name":       {[]string{"a:b"}, "long-enough-password"},
		"short password": {[]string{"dispo"}, "short"},
		"empty":          {[]string{"dispo"}, ""},
	} {
		if err := run(tc.args, strings.NewReader(tc.input), &bytes.Buffer{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
