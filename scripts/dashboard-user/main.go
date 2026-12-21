// Command dashboard-user writes one line of the dashboard users file: the
// name and an Argon2id hash of the password. The password comes from stdin,
// never from an argument, so it does not show up in a process list or the
// shell history:
//
//	read -rs PW && printf '%s' "$PW" | go run ./scripts/dashboard-user alice
//
// Collect one line per person in the GitHub secret DASHBOARD_USERS
// (deploy/orion/README.md, "Dashboard login").
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/dyprodg/hotline-platform/internal/app/wallboard"
)

var userName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "dashboard-user:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 || !userName.MatchString(args[0]) {
		return errors.New("usage: printf '%s' \"$PW\" | dashboard-user NAME (letters, digits, . _ @ -)")
	}
	line, err := bufio.NewReader(io.LimitReader(in, 1025)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	password := strings.TrimRight(line, "\r\n")
	if len(password) < 12 {
		return errors.New("the password needs at least 12 characters")
	}
	if len(password) > 1024 {
		return errors.New("the password is longer than 1024 characters")
	}
	hash, err := wallboard.HashPassword(password)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s:%s\n", args[0], hash)
	return err
}
