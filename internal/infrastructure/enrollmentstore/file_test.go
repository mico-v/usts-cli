package enrollmentstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
)

var target = domain.SelectionTarget{AcademicYear: "2026", Semester: "3", BlockID: "block", CourseID: "course", ClassID: "class"}

func testStore(t *testing.T) Store {
	t.Helper()
	return Store{Directory: filepath.Join(t.TempDir(), "journal"), Scope: "https://fixture.invalid\nfixture-user"}
}
func TestJournalAtomicReloadAndIsolation(t *testing.T) {
	s := testStore(t)
	l, err := s.Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := l.Load(); err != nil || r != nil {
		t.Fatal(r, err)
	}
	r := domain.EnrollmentResult{Target: target, State: domain.EnrollmentSubmitting, Message: "pending", UpdatedAt: time.Now().UTC()}
	if err := l.Save(r); err != nil {
		t.Fatal(err)
	}
	l.Release()
	l.Release()
	l, err = s.Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Load()
	l.Release()
	if err != nil || got == nil || *got != r {
		t.Fatal(got, err)
	}
	for _, changeAccount := range []bool{false, true} {
		copy := s
		other := target
		if changeAccount {
			copy.Scope = "another-user"
		} else {
			other.ClassID = "another-class"
		}
		l, err = copy.Acquire(context.Background(), other)
		if err != nil {
			t.Fatal(err)
		}
		got, err = l.Load()
		l.Release()
		if err != nil || got != nil {
			t.Fatal("cross-scope record leak", got, err)
		}
	}
	entries, _ := os.ReadDir(s.Directory)
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "fixture") || strings.Contains(entry.Name(), "class") {
			t.Fatal("identifier in filename")
		}
	}
}
func TestJournalRejectsUnsafeAndCorruptRecords(t *testing.T) {
	for _, kind := range []string{"invalid-json", "trailing", "schema", "target", "zero-date", "state", "large", "symlink", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			if runtime.GOOS == "windows" && (kind == "permissions" || kind == "symlink") {
				t.Skip("unix permissions/symlink creation")
			}
			s := testStore(t)
			raw, err := s.Acquire(context.Background(), target)
			if err != nil {
				t.Fatal(err)
			}
			l := raw.(*lease)
			defer l.Release()
			r := record{SchemaVersion: 1, Result: domain.EnrollmentResult{Target: target, State: domain.EnrollmentUnknown, UpdatedAt: time.Now()}}
			switch kind {
			case "schema":
				r.SchemaVersion = 2
			case "target":
				r.Result.Target.ClassID = "other"
			case "zero-date":
				r.Result.UpdatedAt = time.Time{}
			case "state":
				r.Result.State = domain.EnrollmentReady
			}
			b, _ := json.Marshal(r)
			switch kind {
			case "invalid-json":
				b = []byte("{")
			case "trailing":
				b = append(b, []byte(" {}")...)
			case "large":
				b = []byte(strings.Repeat("x", 65537))
			}
			if kind == "symlink" {
				file := filepath.Join(t.TempDir(), "victim")
				if err := os.WriteFile(file, b, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(file, l.path); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(l.path, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "permissions" {
				if err := os.Chmod(l.path, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := l.Load(); err == nil {
				t.Fatal("unsafe record accepted")
			}
		})
	}
}
func TestJournalRejectsInvalidSavesAndDirectory(t *testing.T) {
	s := testStore(t)
	l, err := s.Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []domain.EnrollmentResult{{Target: target, State: domain.EnrollmentUnknown}, {Target: target, State: domain.EnrollmentReady, UpdatedAt: time.Now()}, {State: domain.EnrollmentUnknown, UpdatedAt: time.Now()}} {
		if err := l.Save(r); err == nil {
			t.Fatal("invalid record saved")
		}
	}
	l.Release()
	s.Directory = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(s.Directory, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(context.Background(), target); err == nil {
		t.Fatal("file as directory")
	}
	if runtime.GOOS != "windows" {
		s.Directory = filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(t.TempDir(), s.Directory); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Acquire(context.Background(), target); err == nil {
			t.Fatal("symlink as directory")
		}
	}
}
func TestJournalAccountWideLockAndCancellation(t *testing.T) {
	s := testStore(t)
	l, err := s.Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	other := target
	other.ClassID = "another-class"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := s.Acquire(ctx, other); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("account lock not honored: %v", err)
	}
	copy := s
	copy.Scope = "different-account"
	otherLease, err := copy.Acquire(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	otherLease.Release()
	l.Release()
	next, err := s.Acquire(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	next.Release()
}
func TestJournalCrossProcessLock(t *testing.T) {
	if dir := os.Getenv("USTS_TEST_ENROLLMENT_LOCK_DIR"); dir != "" {
		s := Store{Directory: dir, Scope: "process-fixture"}
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		l, err := s.Acquire(ctx, target)
		if l != nil {
			l.Release()
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cross-process lock absent: %v", err)
		}
		return
	}
	s := testStore(t)
	s.Scope = "process-fixture"
	l, err := s.Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalCrossProcessLock$")
	cmd.Env = append(os.Environ(), "USTS_TEST_ENROLLMENT_LOCK_DIR="+s.Directory)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestJournalBlockAliasCannotBypassUncertainSubmission(t *testing.T) {
	s := testStore(t)
	l, err := s.Acquire(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Save(domain.EnrollmentResult{Target: target, State: domain.EnrollmentUnknown, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	l.Release()
	alias := target
	alias.BlockID = "other-block"
	l, err = s.Acquire(context.Background(), alias)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if _, err := l.Load(); err == nil {
		t.Fatal("changing block bypassed existing uncertain class record")
	}
}
