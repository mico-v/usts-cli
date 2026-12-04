package domain

import (
	"strings"
	"time"
)

type SelectionBlock struct {
	ID           string `json:"id"`
	CategoryCode string `json:"categoryCode"`
	Name         string `json:"name"`
}

type SelectionOverview struct {
	Open         bool             `json:"open"`
	AcademicYear string           `json:"academicYear"`
	Semester     string           `json:"semester"`
	Message      string           `json:"message"`
	Blocks       []SelectionBlock `json:"blocks"`
}

type SelectionTarget struct {
	AcademicYear string `json:"academicYear"`
	Semester     string `json:"semester"`
	BlockID      string `json:"blockId"`
	CourseID     string `json:"courseId"`
	ClassID      string `json:"classId"`
}

func (t SelectionTarget) Validate() error {
	if _, err := ValidateTerm(Term{AcademicYear: t.AcademicYear, Semester: t.Semester}); err != nil {
		return err
	}
	if t.Semester == "" {
		return ConfigError("选课必须指定具体学期")
	}
	for _, value := range []string{t.BlockID, t.CourseID, t.ClassID} {
		if (value == "" || strings.TrimSpace(value) != value) || len(value) > 256 || strings.ContainsAny(value, "\x00\r\n,;|/\\") {
			return ConfigError("必须提供有效的板块、课程和单个教学班 ID")
		}
	}
	return nil
}

type SelectableClass struct {
	ID         string `json:"id"`
	CourseID   string `json:"courseId"`
	CourseName string `json:"courseName"`
	Name       string `json:"name"`
	Teacher    string `json:"teacher"`
	Time       string `json:"time"`
	Place      string `json:"place"`
	Capacity   *int   `json:"capacity"`
	Selected   *int   `json:"selected"`
}

type SelectionPage struct {
	BlockID string            `json:"blockId"`
	Page    int               `json:"page"`
	HasMore bool              `json:"hasMore"`
	Items   []SelectableClass `json:"items"`
}

type EnrollmentOffer struct {
	Target SelectionTarget `json:"target"`
	Class  SelectableClass `json:"class"`
	Ready  bool            `json:"ready"`
	Reason string          `json:"reason"`
	// A single-use opaque handle. Remote form fields never cross this boundary.
	Handle string `json:"-"`
}

type EnrollmentState string

const (
	EnrollmentNotSelected EnrollmentState = "not-selected"
	EnrollmentReady       EnrollmentState = "ready"
	EnrollmentFull        EnrollmentState = "full"
	EnrollmentSubmitting  EnrollmentState = "submitting"
	EnrollmentConfirmed   EnrollmentState = "confirmed"
	EnrollmentRejected    EnrollmentState = "rejected"
	EnrollmentUnknown     EnrollmentState = "unknown"
)

type EnrollmentResult struct {
	Target    SelectionTarget `json:"target"`
	State     EnrollmentState `json:"state"`
	Message   string          `json:"message"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

type EnrollmentSubmission struct {
	Accepted bool
	// Only explicit, understood negative responses qualify as Rejected.
	Rejected bool
	Message  string
}
