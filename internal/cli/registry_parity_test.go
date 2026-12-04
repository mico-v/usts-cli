package cli

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
)

// While both implementations live in this repository, keep the legacy command
// names, term flags and declared long options as a migration contract. This is
// intentionally not a claim of complete output/remote-protocol equivalence.
func TestRegistryPreservesTypeScriptCommandsAndFlags(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate legacy registry")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "src", "cli", "registry.ts"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	commands := regexp.MustCompile(`\bid:\s*'([^']+)'`).FindAllStringSubmatchIndex(source, -1)
	if len(commands) == 0 {
		t.Fatal("legacy registry format changed: update the migration contract test")
	}
	optionPattern := regexp.MustCompile(`\.option\(\s*['"]([^'"]+)['"]`)
	longFlagPattern := regexp.MustCompile(`--([a-z][a-z0-9-]*)`)
	termPattern := regexp.MustCompile(`\bterm:\s*true\b`)
	for index, match := range commands {
		name := source[match[2]:match[3]]
		end := len(source)
		if index+1 < len(commands) {
			end = commands[index+1][0]
		}
		body := source[match[1]:end]
		t.Run(name, func(t *testing.T) {
			spec, ok := FindCommand(name)
			if !ok {
				t.Fatalf("legacy command %q has no Go implementation", name)
			}
			if termPattern.MatchString(body) && !spec.Term {
				t.Fatal("legacy academic year/semester flags are missing")
			}
			fs := flag.NewFlagSet(name, flag.ContinueOnError)
			options := spec.NewOptions()
			if holder, ok := options.(commandOptions); ok {
				holder.Common().Bind(fs, spec.Term, !spec.HideJSON)
			}
			if spec.Bind != nil {
				spec.Bind(fs, options)
			}
			for _, option := range optionPattern.FindAllStringSubmatch(body, -1) {
				for _, longFlag := range longFlagPattern.FindAllStringSubmatch(option[1], -1) {
					if fs.Lookup(longFlag[1]) == nil {
						t.Errorf("legacy option --%s is not registered", longFlag[1])
					}
				}
			}
		})
	}
}
