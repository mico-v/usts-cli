package application

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mico-v/usts-cli/internal/domain"
)

var enrollmentTarget = domain.SelectionTarget{AcademicYear: "2026", Semester: "3", BlockID: "block", CourseID: "course", ClassID: "class"}

type enrollmentFake struct {
	events      []string
	prior       *domain.EnrollmentResult
	saved       []domain.EnrollmentResult
	selected    []bool
	selectedErr error
	prepareErr  error
	sendErr     error
	saveErr     error
	loadErr     error
	offer       domain.EnrollmentOffer
	submission  domain.EnrollmentSubmission
	submit      func()
	released    bool
}

func newEnrollmentFake() *enrollmentFake {
	return &enrollmentFake{offer: domain.EnrollmentOffer{Target: enrollmentTarget, Ready: true, Handle: "opaque"}, submission: domain.EnrollmentSubmission{Accepted: true}}
}
func (f *enrollmentFake) Acquire(context.Context, domain.SelectionTarget) (EnrollmentLease, error) {
	f.events = append(f.events, "lock")
	return f, nil
}
func (f *enrollmentFake) Load() (*domain.EnrollmentResult, error) {
	f.events = append(f.events, "load")
	return f.prior, f.loadErr
}
func (f *enrollmentFake) Save(r domain.EnrollmentResult) error {
	f.events = append(f.events, "save:"+string(r.State))
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, r)
	copy := r
	f.prior = &copy
	return nil
}
func (f *enrollmentFake) Release() { f.released = true }
func (f *enrollmentFake) PrepareEnrollment(context.Context, domain.SelectionTarget) (domain.EnrollmentOffer, error) {
	f.events = append(f.events, "prepare")
	return f.offer, f.prepareErr
}
func (f *enrollmentFake) SubmitEnrollment(context.Context, domain.EnrollmentOffer) (domain.EnrollmentSubmission, error) {
	f.events = append(f.events, "submit")
	if f.submit != nil {
		f.submit()
	}
	return f.submission, f.sendErr
}
func (f *enrollmentFake) HasSelectedClass(context.Context, domain.SelectionTarget) (bool, error) {
	f.events = append(f.events, "selected")
	if len(f.selected) == 0 {
		return false, f.selectedErr
	}
	v := f.selected[0]
	f.selected = f.selected[1:]
	return v, f.selectedErr
}
func enrollOptions() EnrollmentOptions {
	return EnrollmentOptions{Target: enrollmentTarget, Confirm: true}
}
func hasEvent(f *enrollmentFake, event string) bool {
	for _, e := range f.events {
		if e == event {
			return true
		}
	}
	return false
}

func TestEnrollmentDryRunAndCheckNeverSubmit(t *testing.T) {
	for _, check := range []bool{false, true} {
		t.Run(map[bool]string{false: "preflight", true: "check"}[check], func(t *testing.T) {
			f := newEnrollmentFake()
			o := enrollOptions()
			o.Confirm = false
			o.Check = check
			r, err := Enroll(context.Background(), f, f, o)
			if err != nil {
				t.Fatal(err)
			}
			if hasEvent(f, "submit") || len(f.saved) != 0 {
				t.Fatalf("read-only operation wrote state: %+v", f.events)
			}
			want := domain.EnrollmentReady
			if check {
				want = domain.EnrollmentNotSelected
			}
			if r.State != want {
				t.Fatal(r)
			}
			if !check && hasEvent(f, "lock") {
				t.Fatal("preflight requires no journal")
			}
		})
	}
}
func TestEnrollmentDurableOrderAndConfirmed(t *testing.T) {
	f := newEnrollmentFake()
	f.selected = []bool{false, true}
	r, err := Enroll(context.Background(), f, f, enrollOptions())
	if err != nil || r.State != domain.EnrollmentConfirmed {
		t.Fatalf("%+v %v", r, err)
	}
	want := []string{"lock", "load", "selected", "prepare", "save:submitting", "submit", "selected", "save:confirmed"}
	if !reflect.DeepEqual(f.events, want) || !f.released {
		t.Fatal(f.events)
	}
}
func TestEnrollmentAmbiguitySurvivesRestartWithoutReplay(t *testing.T) {
	for _, state := range []domain.EnrollmentState{domain.EnrollmentSubmitting, domain.EnrollmentUnknown, domain.EnrollmentConfirmed} {
		t.Run(string(state), func(t *testing.T) {
			f := newEnrollmentFake()
			f.prior = &domain.EnrollmentResult{Target: enrollmentTarget, State: state, UpdatedAt: time.Now().Add(-time.Hour)}
			r, err := Enroll(context.Background(), f, f, enrollOptions())
			if err == nil || r.State != domain.EnrollmentUnknown || hasEvent(f, "submit") || hasEvent(f, "prepare") {
				t.Fatalf("%+v %v %+v", r, err, f.events)
			}
		})
	}
}
func TestEnrollmentReconcilesLostResponse(t *testing.T) {
	for _, sendErr := range []error{nil, context.DeadlineExceeded} {
		f := newEnrollmentFake()
		f.sendErr = sendErr
		f.selected = []bool{false, true}
		r, err := Enroll(context.Background(), f, f, enrollOptions())
		if err != nil || r.State != domain.EnrollmentConfirmed {
			t.Fatalf("%+v %v", r, err)
		}
	}
}
func TestEnrollmentUnknownAndCanceledWritesNeverRetry(t *testing.T) {
	for _, cancelDuring := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		f := newEnrollmentFake()
		if cancelDuring {
			f.submit = cancel
		}
		r, err := Enroll(ctx, f, f, enrollOptions())
		cancel()
		if err == nil || r.State != domain.EnrollmentUnknown {
			t.Fatalf("%+v %v", r, err)
		}
		count := 0
		for _, e := range f.events {
			if e == "selected" {
				count++
			}
		}
		if cancelDuring && count != 1 {
			t.Fatal("detached read after cancellation")
		}
		f.events = nil
		_, err = Enroll(context.Background(), f, f, enrollOptions())
		if err == nil || hasEvent(f, "submit") {
			t.Fatal("replayed ambiguous write")
		}
	}
}
func TestEnrollmentGuardsAndFailures(t *testing.T) {
	boom := errors.New("failed")
	cases := []struct {
		name  string
		setup func(*enrollmentFake, *EnrollmentOptions)
	}{
		{"save before send fails", func(f *enrollmentFake, o *EnrollmentOptions) { f.saveErr = boom }},
		{"corrupt journal", func(f *enrollmentFake, o *EnrollmentOptions) { f.loadErr = boom }},
		{"selected list failure", func(f *enrollmentFake, o *EnrollmentOptions) { f.selectedErr = boom }},
		{"prepare failure", func(f *enrollmentFake, o *EnrollmentOptions) { f.prepareErr = boom }},
		{"mismatched offer", func(f *enrollmentFake, o *EnrollmentOptions) { f.offer.Target.ClassID = "other" }},
		{"missing handle", func(f *enrollmentFake, o *EnrollmentOptions) { f.offer.Handle = "" }},
		{"full", func(f *enrollmentFake, o *EnrollmentOptions) { f.offer.Ready = false }},
		{"cooldown", func(f *enrollmentFake, o *EnrollmentOptions) {
			f.prior = &domain.EnrollmentResult{Target: enrollmentTarget, State: domain.EnrollmentRejected, UpdatedAt: time.Now()}
		}},
		{"invalid interval", func(f *enrollmentFake, o *EnrollmentOptions) { o.Interval = time.Millisecond }},
		{"conflicting options", func(f *enrollmentFake, o *EnrollmentOptions) { o.Check = true }},
		{"wait without consent", func(f *enrollmentFake, o *EnrollmentOptions) { o.Confirm = false; o.MaxWait = time.Second }},
		{"unbounded wait", func(f *enrollmentFake, o *EnrollmentOptions) { o.MaxWait = time.Hour }},
		{"invalid target", func(f *enrollmentFake, o *EnrollmentOptions) { o.Target.ClassID = "a,b" }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			f := newEnrollmentFake()
			o := enrollOptions()
			tt.setup(f, &o)
			_, err := Enroll(context.Background(), f, f, o)
			if err == nil || hasEvent(f, "submit") {
				t.Fatalf("%v %+v", err, f.events)
			}
		})
	}
	f := newEnrollmentFake()
	if _, err := Enroll(context.Background(), f, nil, enrollOptions()); err == nil || len(f.events) != 0 {
		t.Fatal("journal required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Enroll(ctx, f, f, enrollOptions()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestEnrollmentAlreadySelectedAndExplicitRejection(t *testing.T) {
	f := newEnrollmentFake()
	f.selected = []bool{true}
	r, err := Enroll(context.Background(), f, f, enrollOptions())
	if err != nil || r.State != domain.EnrollmentConfirmed || hasEvent(f, "submit") {
		t.Fatal(r, err)
	}
	f = newEnrollmentFake()
	f.submission = domain.EnrollmentSubmission{Rejected: true, Message: "full"}
	r, err = Enroll(context.Background(), f, f, enrollOptions())
	if err == nil || r.State != domain.EnrollmentRejected || f.prior.State != domain.EnrollmentRejected {
		t.Fatal(r, err)
	}
}
func TestEnrollmentCapacityPollingOnlyReads(t *testing.T) {
	f := newEnrollmentFake()
	f.offer.Ready = false
	f.offer.Reason = "full"
	o := enrollOptions()
	o.MaxWait = time.Second
	polls := 0
	o.Sleep = func(ctx context.Context, d time.Duration) error {
		polls++
		if polls == 2 {
			f.offer.Ready = true
			f.selected = []bool{true}
		}
		return nil
	}
	r, err := Enroll(context.Background(), f, f, o)
	if err != nil || r.State != domain.EnrollmentConfirmed || polls != 2 {
		t.Fatal(r, err, polls)
	}
	f = newEnrollmentFake()
	f.offer.Ready = false
	o.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if _, err = Enroll(context.Background(), f, f, o); !errors.Is(err, context.Canceled) || hasEvent(f, "submit") {
		t.Fatal(err)
	}
	f = newEnrollmentFake()
	f.offer.Ready = false
	o.Sleep = func(context.Context, time.Duration) error { return nil }
	if _, err = Enroll(context.Background(), f, f, o); err == nil || hasEvent(f, "submit") {
		t.Fatal("polling must be bounded")
	}
}
