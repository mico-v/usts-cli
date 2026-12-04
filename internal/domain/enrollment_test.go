package domain

import "testing"

func TestEnrollmentTargetRequiresConcreteSingleIDs(t *testing.T) {
	good := SelectionTarget{AcademicYear: "2026", Semester: "3", BlockID: "block", CourseID: "course", ClassID: "class"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", " ", "a,b", "a/b", "a\\b", "a;b", "a|b", "x\n", "\x00x", " x", "x "} {
		bad := good
		bad.ClassID = id
		if err := bad.Validate(); err == nil {
			t.Fatalf("accepted %q", id)
		}
	}
	bad := good
	bad.Semester = ""
	if err := bad.Validate(); err == nil {
		t.Fatal("concrete term required")
	}
	for _, code := range []ErrorCode{CodeSelectionUnavailable, CodeEnrollmentRejected, CodeEnrollmentUnknown} {
		err := NewError(code, "fixture")
		if ExitCode(err) != 7 {
			t.Fatal(code, ExitCode(err))
		}
		app, _ := AsAppError(err)
		if app.Retryable {
			t.Fatal("enrollment error must not invite automatic writes")
		}
	}
}
