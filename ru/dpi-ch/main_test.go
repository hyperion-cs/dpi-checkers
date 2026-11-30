package main

import (
	"flag"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestInvalidFlags(t *testing.T) {
	if args := flag.Args(); len(args) > 0 {
		os.Args = append(os.Args[:1], args...)
		flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
		main()
		return
	}

	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"empty import", []string{"--import-all=", "--all", "--version"}, "report path must not be empty"},
		{"unknown UI", []string{"--ui=invalid"}, "unknown --ui value: invalid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string{"-test.run=^TestInvalidFlags$", "--"}, test.args...)
			out, err := exec.Command(os.Args[0], args...).CombinedOutput()
			if err == nil || !strings.Contains(string(out), test.want) {
				t.Fatalf("got %v and output %q, want error with %q", err, out, test.want)
			}
		})
	}
}
