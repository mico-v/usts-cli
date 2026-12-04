package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mico-v/usts-cli/internal/domain"
)

func TestEnrollmentCLIRejectsUnsafeArgumentsBeforeSessionAccess(t *testing.T) {
	spec, _ := FindCommand("enroll")
	valid := []string{"-y", "2026", "-t", "3", "--block-id", "block", "--course-id", "course", "--class-id", "class"}
	for _, args := range [][]string{
		nil, {"--confirm"}, append(append([]string{}, valid...), "--confirm", "--check"),
		append(append([]string{}, valid...), "--wait", "1s"), append(append([]string{}, valid...), "--interval", "1s"),
		append(append([]string{}, valid...), "--confirm", "--wait", "31m"),
	} {
		app := &App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
		err := spec.Execute(context.Background(), app, args)
		if err == nil || domain.ExitCode(err) != 2 {
			t.Fatal(args, err)
		}
	}
}
func TestSelectionCLIRejectsInvalidPagesBeforeSessionAccess(t *testing.T) {
	spec, _ := FindCommand("selection")
	for _, args := range [][]string{{"--page", "0"}, {"--page", "101"}, {"--page", "2"}} {
		err := spec.Execute(context.Background(), &App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}, args)
		if err == nil || domain.ExitCode(err) != 2 {
			t.Fatal(args, err)
		}
	}
}
func TestEnrollmentHelpAndExplicitNonInteractiveRegistration(t *testing.T) {
	for _, name := range []string{"selection", "enroll"} {
		spec, ok := FindCommand(name)
		if !ok {
			t.Fatal(name)
		}
		var buf bytes.Buffer
		if err := spec.Execute(context.Background(), &App{Out: &buf}, []string{"--help"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "--block-id") {
			t.Fatal(buf.String())
		}
	}
	for _, spec := range QueryCommands() {
		if spec.Name == "enroll" {
			t.Fatal("write command must not appear in query menu")
		}
	}
	var buf bytes.Buffer
	if err := RunHelp(&App{Out: &buf}, "enrollment"); err != nil || !strings.Contains(buf.String(), "--check") {
		t.Fatal(buf.String(), err)
	}
}
